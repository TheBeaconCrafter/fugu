package pufferpanel

// Errors added by Fugu for user management and auditing. Codes are stable identifiers the frontend translates.

var ErrAccountSuspended = CreateError("account suspended", "ErrAccountSuspended")
var ErrAccountLocked = CreateError("account locked", "ErrAccountLocked")
var ErrPasswordChangeRequired = CreateError("password change required", "ErrPasswordChangeRequired")
var ErrCannotModifySelf = CreateError("this action cannot be performed on your own account", "ErrCannotModifySelf")
var ErrLastAdmin = CreateError("this action would leave the panel without an active administrator", "ErrLastAdmin")
var ErrInvalidUserStatus = CreateError("invalid user status", "ErrInvalidUserStatus")
var ErrInvalidBulkAction = CreateError("invalid bulk action", "ErrInvalidBulkAction")
var ErrRoleExists = CreateError("a role with this name already exists", "ErrRoleExists")

// ErrUnknownScope is returned when a request names a scope that does not exist.
func ErrUnknownScope(scope string) *Error {
	return CreateError("unknown scope ${scope}", "ErrUnknownScope").Metadata(map[string]interface{}{"scope": scope})
}

// ErrInvalidField is returned for query or body values that are not accepted.
func ErrInvalidField(field string) *Error {
	return CreateError("${field} is invalid", "ErrInvalidField").Metadata(map[string]interface{}{"field": field})
}
