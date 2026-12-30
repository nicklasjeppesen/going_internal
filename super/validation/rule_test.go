package validation

import "testing"

// Without a rules.json only the first lookup was told so; the next one read a
// config that wasn't there, so the first validation error in such an app was a
// panic.
func TestValidateWithoutARulesFile(t *testing.T) {
	type loginForm struct {
		Email    string `json:"email" validate:"required"`
		Password string `json:"password" validate:"required"`
	}
	for range 2 {
		ok, errors := Validate(loginForm{})
		if ok || len(errors["email"]) != 1 || errors["password"][0] != "Ugyldig værdi for regel 'required'" {
			t.Fatalf("Validate = %v %v", ok, errors)
		}
	}
}
