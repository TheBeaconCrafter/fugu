package services

import (
	"unicode"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
)

// CheckPasswordPolicy checks a password against a minimum length and a complexity level
// (config.PasswordComplexityNone, Mixed or Strong). The minimum never drops below upstream's 8 characters.
func CheckPasswordPolicy(password string, minLength int, complexity string) error {
	if minLength < 8 {
		minLength = 8
	}
	if minLength > config.PasswordMaxLength {
		minLength = config.PasswordMaxLength
	}
	if len(password) < minLength {
		return pufferpanel.ErrFieldLength("password", minLength, config.PasswordMaxLength)
	}

	if complexity == config.PasswordComplexityNone || complexity == "" {
		return nil
	}

	var upper, lower, digit, symbol bool
	for _, r := range password {
		switch {
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsLower(r):
			lower = true
		case unicode.IsDigit(r):
			digit = true
		case unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsSpace(r):
			symbol = true
		}
	}

	if !upper || !lower || !digit {
		return pufferpanel.ErrFieldInvalid("password", "needs upper and lower case letters and a digit")
	}
	if complexity == config.PasswordComplexityStrong && !symbol {
		return pufferpanel.ErrFieldInvalid("password", "needs a symbol")
	}
	return nil
}
