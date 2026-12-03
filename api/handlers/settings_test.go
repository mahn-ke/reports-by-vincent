package handlers

import "testing"

func TestSettingValid(t *testing.T) {
	for _, c := range []struct {
		key, value string
		ok         bool
	}{
		{"sex", "male", true}, {"sex", "", true}, {"sex", "other", false},
		{"assisted", "194", true}, {"assisted", "194,475", true}, {"assisted", "none", true}, {"assisted", "", true},
		{"assisted", "194,", false}, {"assisted", "x", false}, {"assisted", "1;DROP", false},
	} {
		valid, known := settingValid[c.key]
		if !known || valid(c.value) != c.ok {
			t.Errorf("%s=%q: want valid=%v", c.key, c.value, c.ok)
		}
	}
	if _, known := settingValid["password"]; known {
		t.Error("only known settings may be stored")
	}
}
