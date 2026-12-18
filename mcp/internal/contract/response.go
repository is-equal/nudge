package contract

// Response is the envelope of every tool result. success is true only when the whole call
// succeeded: a batch with one failed item reports false, with the per-item results in data.
type Response struct {
	Success     bool     `json:"success"`
	Operation   string   `json:"operation"`
	OperationID string   `json:"operation_id,omitempty"`
	Summary     string   `json:"summary"`
	Data        any      `json:"data"`
	Warnings    []string `json:"warnings"`
	Errors      []*Error `json:"errors"`
}

// Result is what a tool handler returns. The registration wrapper turns it into a Response.
type Result struct {
	Summary string
	Data    any
	// Essentials is what a successful call of a tool that changes something keeps in data when
	// the full response is over the size limit, for example the backup id. Without it, data is
	// null. A read-only tool does not need it: its oversize response fails.
	Essentials any
	Warnings   []string
	// Errors makes the call fail. A batch adds one error per failed item, with On(item).
	Errors []*Error
	// Resources names what the call touched, for the audit log only: paths, refs, remotes.
	// Never put content, messages or arguments here.
	Resources []string
}

// OK is a successful result.
func OK(summary string, data any) Result { return Result{Summary: summary, Data: data} }

// Fail is a failed result with one error.
func Fail(summary string, err *Error) Result { return Result{Summary: summary, Errors: []*Error{err}} }

// Semantics says how a batch behaves, so the agent never assumes all-or-nothing.
type Semantics string

const (
	// Independent: each item runs on its own; some may succeed while others fail.
	Independent Semantics = "independent"
	// AllOrNothing: if one item fails, the server reverts the items it already applied.
	AllOrNothing Semantics = "all_or_nothing"
)

// ItemError is the per-item failure inside a batch's data.results.
type ItemError struct {
	Code    Code   `json:"error_code"`
	Message string `json:"error_message"`
}

// AsItem converts an Error for a batch item.
func AsItem(e *Error) *ItemError {
	if e == nil {
		return nil
	}
	return &ItemError{Code: e.Code, Message: e.Message}
}
