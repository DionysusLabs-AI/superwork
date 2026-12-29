package apperr

import (
	"errors"
	"fmt"
)

const (
	CodeUnauthenticated    = "E_UNAUTHENTICATED"
	CodeForbidden          = "E_FORBIDDEN"
	CodeAuthzDenied        = "E_AUTHZ_DENIED"
	CodeValidation         = "E_VALIDATION"
	CodeSchema             = "E_SCHEMA"
	CodeNotFound           = "E_NOT_FOUND"
	CodeConflict           = "E_CONFLICT"
	CodeVersionConflict    = "E_VERSION_CONFLICT"
	CodeBudgetExceeded     = "E_BUDGET_EXCEEDED"
	CodeDepthExceeded      = "E_DEPTH_EXCEEDED"
	CodeToolLoop           = "E_TOOL_LOOP"
	CodeApprovalRequired   = "E_APPROVAL_REQUIRED"
	CodeApprovalRejected   = "E_APPROVAL_REJECTED"
	CodeApprovalExpired    = "E_APPROVAL_EXPIRED"
	CodeQuotaExceeded      = "E_QUOTA_EXCEEDED"
	CodeModelUnavailable   = "E_MODEL_UNAVAILABLE"
	CodeModelToolUnsupport = "E_MODEL_TOOL_UNSUPPORTED"
	CodeModelRateLimit     = "E_MODEL_RATE_LIMIT"
	CodeLicenseInvalid     = "E_LICENSE_INVALID"
	CodeLicenseExpired     = "E_LICENSE_EXPIRED"
	CodeLicenseLimit       = "E_LICENSE_LIMIT"
	CodePackRequires       = "E_PACK_REQUIRES"
	CodePackSignature      = "E_PACK_SIGNATURE"
	CodeSandboxDisabled    = "E_SANDBOX_DISABLED"
	CodeSafetyBlocked      = "E_SAFETY_BLOCKED"
	CodeFeatureDisabled    = "E_FEATURE_DISABLED"
	CodeExecFailed         = "E_CODE_EXEC_FAILED"
	CodeToolRateLimit      = "E_TOOL_RATE_LIMITED"
	CodeToolFailed         = "E_TOOL_FAILED"
	CodePluginUnavailable  = "E_PLUGIN_UNAVAILABLE"
	CodeInternal           = "E_INTERNAL"
)

// E is the canonical SuperWork error. Every HTTP error body is
// {"error":{"code":"E_...","message":"...","retryable":false,"details":{},"request_id":"..."}}
type E struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Retryable bool           `json:"retryable"`
	Details   map[string]any `json:"details,omitempty"`
	HTTP      int            `json:"-"`
	RequestID string         `json:"request_id,omitempty"`
}

func (e *E) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Message) }

func New(code, msg string) *E {
	return &E{Code: code, Message: msg, HTTP: httpStatus(code)}
}

func (e *E) WithDetails(d map[string]any) *E {
	e.Details = d
	return e
}

func (e *E) WithHTTP(status int) *E {
	e.HTTP = status
	return e
}

func (e *E) Retry() *E {
	e.Retryable = true
	return e
}

func Wrap(err error) *E {
	if err == nil {
		return nil
	}
	var e *E
	if errors.As(err, &e) {
		if e.HTTP == 0 {
			e.HTTP = httpStatus(e.Code)
		}
		return e
	}
	return &E{Code: CodeInternal, Message: err.Error(), HTTP: 500}
}

func httpStatus(code string) int {
	switch code {
	case CodeUnauthenticated:
		return 401
	case CodeForbidden, CodeAuthzDenied, CodeLicenseLimit, CodePackSignature:
		return 403
	case CodeValidation, CodeSchema, CodePackRequires, CodeSafetyBlocked:
		return 400
	case CodeNotFound:
		return 404
	case CodeConflict, CodeVersionConflict:
		return 409
	case CodeQuotaExceeded:
		return 429
	case CodeLicenseInvalid, CodeLicenseExpired:
		return 402
	case CodeModelUnavailable, CodeModelToolUnsupport:
		return 503
	case CodeModelRateLimit, CodeToolRateLimit:
		return 429
	default:
		return 500
	}
}
