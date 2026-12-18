// Package contract holds what git-mcp and filesystem-mcp share: the response envelope, the stable
// error codes, the allowed roots, tool registration with its policy and audit log, and the stdio
// entry point. Each server keeps its own tools; this package knows nothing about git or files.
package contract

import "fmt"

// Code is a stable error code. Agents branch on the code, never on the message, so a code never
// changes its meaning. Add a code to docs/mcp/contract.md in the same change.
type Code string

const (
	InvalidArgument                Code = "INVALID_ARGUMENT"
	InvalidPath                    Code = "INVALID_PATH"
	PathNotAllowed                 Code = "PATH_NOT_ALLOWED"
	RepositoryNotFound             Code = "REPOSITORY_NOT_FOUND"
	AmbiguousTarget                Code = "AMBIGUOUS_TARGET"
	PermissionDenied               Code = "PERMISSION_DENIED"
	AuthorizationRequired          Code = "AUTHORIZATION_REQUIRED"
	SignatureAuthorizationRequired Code = "SIGNATURE_AUTHORIZATION_REQUIRED"
	RemoteAuthenticationFailed     Code = "REMOTE_AUTHENTICATION_FAILED"
	ResourceNotFound               Code = "RESOURCE_NOT_FOUND"
	ResourceAlreadyExists          Code = "RESOURCE_ALREADY_EXISTS"
	ContentMismatch                Code = "CONTENT_MISMATCH"
	ConcurrentModification         Code = "CONCURRENT_MODIFICATION"
	InvalidState                   Code = "INVALID_STATE"
	GitConflict                    Code = "GIT_CONFLICT"
	GitCommandFailed               Code = "GIT_COMMAND_FAILED"
	UnsupportedContent             Code = "UNSUPPORTED_CONTENT"
	LimitExceeded                  Code = "LIMIT_EXCEEDED"
	ResponseTooLarge               Code = "RESPONSE_TOO_LARGE"
	OperationTimeout               Code = "OPERATION_TIMEOUT"
	OperationCancelled             Code = "OPERATION_CANCELLED"
	InternalError                  Code = "INTERNAL_ERROR"
)

// traits gives each code its default retry and user-action flags, so every tool reports them the
// same way. A tool may still override them on one error.
var traits = map[Code]struct{ retryable, userAction bool }{
	InvalidArgument:                {false, false},
	InvalidPath:                    {false, false},
	PathNotAllowed:                 {false, true},
	RepositoryNotFound:             {false, false},
	AmbiguousTarget:                {false, false},
	PermissionDenied:               {false, true},
	AuthorizationRequired:          {false, true},
	SignatureAuthorizationRequired: {true, true},
	RemoteAuthenticationFailed:     {true, true},
	ResourceNotFound:               {false, false},
	ResourceAlreadyExists:          {false, false},
	ContentMismatch:                {false, false},
	ConcurrentModification:         {true, false},
	InvalidState:                   {false, false},
	GitConflict:                    {false, false},
	GitCommandFailed:               {false, false},
	UnsupportedContent:             {false, false},
	LimitExceeded:                  {false, false},
	ResponseTooLarge:               {false, false},
	OperationTimeout:               {true, false},
	OperationCancelled:             {true, false},
	InternalError:                  {false, true},
}

// Error is one problem in a response. Message is short and says what to do next. It never holds a
// stack trace, a secret or file content.
type Error struct {
	Code       Code   `json:"code"`
	Message    string `json:"message"`
	Retryable  bool   `json:"retryable"`
	UserAction bool   `json:"requires_user_action"`
	Target     string `json:"target,omitempty"`
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

// Errorf builds an Error with the default flags of its code.
func Errorf(code Code, format string, args ...any) *Error {
	t := traits[code]
	return &Error{Code: code, Message: fmt.Sprintf(format, args...), Retryable: t.retryable, UserAction: t.userAction}
}

// On names the path, ref or item that the error is about.
func (e *Error) On(target string) *Error {
	e.Target = target
	return e
}
