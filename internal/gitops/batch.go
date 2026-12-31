package gitops

import (
	"fmt"

	"github.com/is-equal/nudge/internal/contract"
)

// maxBatch bounds the items of one call that deletes several things.
const maxBatch = 100

// oneOrMany returns the items of a call that takes one item or a list: the single item, or the
// list, never both. many is true for the list, whose result has one entry per item.
func oneOrMany(one string, list []string, single, plural string) (items []string, many bool, err *contract.Error) {
	switch {
	case one != "" && len(list) > 0:
		return nil, false, contract.Errorf(contract.InvalidArgument, "give %s or %s, not both", single, plural)
	case one != "":
		return []string{one}, false, nil
	case len(list) > 0:
		return list, true, nil
	}
	return nil, false, contract.Errorf(contract.InvalidArgument, "give %s, or %s for several in one call", single, plural)
}

// each runs one for every item and reports each on its own, so one failed item does not stop the
// others. key names the item in its entry, and noun says what the summary counts. A call for one
// item returns the result of that item as it is.
func each(items []string, many bool, key, noun string, one func(item string) contract.Result) contract.Result {
	if !many {
		return one(items[0])
	}
	res := contract.Result{}
	results := make([]map[string]any, 0, len(items))
	done := 0
	for _, item := range items {
		r := one(item)
		entry := map[string]any{key: item, "ok": len(r.Errors) == 0}
		if data, ok := r.Data.(map[string]any); ok {
			for k, v := range data {
				entry[k] = v
			}
		}
		if len(r.Errors) > 0 {
			entry["error_code"], entry["error_message"] = r.Errors[0].Code, r.Errors[0].Message
			res.Errors = append(res.Errors, r.Errors[0].On(item))
		} else {
			done++
		}
		res.Resources = append(res.Resources, r.Resources...)
		res.Warnings = append(res.Warnings, r.Warnings...)
		results = append(results, entry)
	}
	res.Summary = fmt.Sprintf("%d of %d %s", done, len(items), noun)
	res.Data = map[string]any{"semantics": contract.Independent, "results": results}
	return res
}
