package utils

import "testing"

func TestExpandVariables(t *testing.T) {
	t.Setenv("POLO_TEST_SECRET", "s3cret")
	cases := map[string]string{
		"TOKEN=${POLO_TEST_SECRET}":            "TOKEN=s3cret",
		"URL=https://ci:${POLO_TEST_SECRET}@x": "URL=https://ci:s3cret@x",
		"UNSET=${POLO_TEST_UNSET}":             "UNSET=",
		"LITERAL=$${POLO_TEST_SECRET}":         "LITERAL=${POLO_TEST_SECRET}",
		"BARE=$POLO_TEST_SECRET":               "BARE=$POLO_TEST_SECRET",
	}
	for in, want := range cases {
		if got := ExpandVariables(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
