package main

import "testing"

func TestRemoveUdemyDiscountNotice(t *testing.T) {
	notice := `{&quot;title&quot;:&quot;We&#x27;re sorry, but you are not eligible for this discount&quot;,&quot;udStyle&quot;:&quot;warning&quot;}`
	other := `{&quot;title&quot;:&quot;Saved&quot;}`
	for in, want := range map[string]string{
		`{&quot;uiMessages&quot;:[` + notice + `]}`:               `{&quot;uiMessages&quot;:[]}`,
		`{&quot;uiMessages&quot;:[` + notice + `,` + other + `]}`: `{&quot;uiMessages&quot;:[` + other + `]}`,
		`{&quot;uiMessages&quot;:[` + other + `]}`:                `{&quot;uiMessages&quot;:[` + other + `]}`,
	} {
		if got := string(removeUdemyDiscountNotice([]byte(in))); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}
