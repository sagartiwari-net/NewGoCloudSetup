package main

import (
	"net/http"
	"testing"
)

func TestStaticCacheKeepsHostsApart(t *testing.T) {
	t.Chdir(t.TempDir())
	owner, tanveer := "owner.example.test", "reseller.example.test"
	putStaticCached(http.MethodGet, owner, "/app.css", 200, "text/css", "", []byte("url(https://"+owner+"/a)"))
	if getStaticCached(http.MethodGet, tanveer, "/app.css") != nil {
		t.Fatal("another host got the owner's file")
	}
	if ent := getStaticCached(http.MethodHead, owner, "/app.css"); ent == nil || ent.status != 200 {
		t.Fatal("the owner's file was not cached")
	}
}
