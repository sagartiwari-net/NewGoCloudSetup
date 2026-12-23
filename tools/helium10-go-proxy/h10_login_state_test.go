package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWrapHeliumCheckLogin(t *testing.T) {
	type answer struct {
		Logged bool   `json:"logged"`
		Plan   string `json:"plan"`
	}
	for _, logged := range []string{"true", "false"} {
		var got struct {
			answer
			Data *answer `json:"data"`
		}
		out := wrapHeliumCheckLogin([]byte(`{"logged":` + logged + `,"plan":"diamond"}`))
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		want := answer{logged == "true", "diamond"}
		if got.Data == nil || *got.Data != want || got.answer != want {
			t.Fatalf("logged=%s: got %s", logged, out)
		}
	}
	for _, same := range []string{`{"data":{"logged":true},"logged":true}`, `{"error":"x"}`, `[]`, `<html>`, ``} {
		if out := string(wrapHeliumCheckLogin([]byte(same))); out != same {
			t.Fatalf("%q changed to %q", same, out)
		}
	}
}

// Same code from two Helium releases: only the minified names differ.
func TestLoginLockoutRemovedAcrossReleases(t *testing.T) {
	for _, n := range [][4]string{{"bG", "_G", "CG", "it"}, {"SG", "yG", "TG", "it"}, {"$a", "b$", "c_", "d1"}} {
		in := strings.NewReplacer("FLAG", n[0], "API", n[1], "CLEAR", n[2], "OUT", n[3]).Replace(
			"wG=X(s,`checkLogin`,e=>FLAG?new Promise(()=>{}):API.get(),{fulfilled:({result:e})=>{!e.logged&&!FLAG&&(FLAG=!0,CLEAR(),OUT())},rejected:()=>{FLAG||(FLAG=!0,OUT())}})")
		want := strings.NewReplacer("API", n[1], "CLEAR", n[2], "OUT", n[3]).Replace(
			"wG=X(s,`checkLogin`,e=>API.get(),{fulfilled:({result:e})=>{!e.logged&&(CLEAR(),OUT())},rejected:()=>{OUT()}})")
		if got := string(rewriteBody([]byte(in), nil)); got != want {
			t.Fatalf("got  %s\nwant %s", got, want)
		}
	}
	keep := "Sae=new Promise(()=>{}),x=1"
	if got := string(rewriteBody([]byte(keep), nil)); got != keep {
		t.Fatalf("unrelated code changed: %s", got)
	}
}
