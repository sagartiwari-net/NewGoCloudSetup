package seoshope

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"panel-api/automation"
	"strings"
	"testing"
)

func TestExtractGateURL(t *testing.T) {
	body := `<script>window.location.href = "https:\/\/semnew.accesstool.in\/analytics\/overview\/\/?_gt=abc&_acct=1";</script>`
	got := extractGateURL(body)
	if !strings.Contains(got, "semnew.accesstool.in") || !strings.Contains(got, "_gt=abc") {
		t.Fatalf("gate=%q", got)
	}
}

func TestPoolGroupAcct(t *testing.T) {
	if PoolGroupForAcct(3) != "seoshope_acct_3" {
		t.Fatal(PoolGroupForAcct(3))
	}
	if AcctFromPoolGroup("seoshope_acct_4") != 4 {
		t.Fatal(AcctFromPoolGroup("seoshope_acct_4"))
	}
	if AcctFromPoolGroup("other") != 0 {
		t.Fatal("expected 0")
	}
	if AuditPoolGroupForAcct(2) != "seoshope_audit_2" {
		t.Fatal(AuditPoolGroupForAcct(2))
	}
	if AuditAcctFromPoolGroup("seoshope_audit_5") != 5 {
		t.Fatal(AuditAcctFromPoolGroup("seoshope_audit_5"))
	}
	if AuditAcctFromPoolGroup("seoshope_acct_1") != 0 {
		t.Fatal("toolkit group must not parse as audit")
	}
}

func TestCaptureAuditAcctNeedsPortal(t *testing.T) {
	_, err := CaptureAuditAcct(context.Background(), nil, 1)
	if err == nil {
		t.Fatal("expected error")
	}
	_, err = CaptureAuditAcct(context.Background(), []automation.Cookie{{Name: "PHPSESSID", Value: "x"}}, 0)
	if err == nil {
		t.Fatal("expected bad acct error")
	}
}

func TestAvailableAcctsFilterLogic(t *testing.T) {
	body := []byte(`{"ok":true,"bots":{"semrushacc1":{"ok":true,"accounts":[
		{"acct":1,"working":true,"web":100},
		{"acct":2,"working":false,"web":10},
		{"acct":3,"working":true,"web":5000},
		{"acct":5,"working":true,"web":10}
	]}}}`)
	var payload struct {
		OK   bool `json:"ok"`
		Bots map[string]struct {
			OK       bool `json:"ok"`
			Accounts []struct {
				Acct    int  `json:"acct"`
				Working bool `json:"working"`
				Web     int  `json:"web"`
			} `json:"accounts"`
		} `json:"bots"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	seen := map[int]bool{}
	for _, bot := range payload.Bots {
		for _, a := range bot.Accounts {
			if a.Working && a.Web < safeWebLimit {
				seen[a.Acct] = true
			}
		}
	}
	if !(seen[1] && seen[5] && !seen[2] && !seen[3]) {
		t.Fatalf("seen=%v", seen)
	}
}

func TestCaptureAcctNeedsPortal(t *testing.T) {
	_, err := CaptureAcct(context.Background(), nil, 1)
	if err == nil {
		t.Fatal("expected error")
	}
	_, err = CaptureAcct(context.Background(), []automation.Cookie{{Name: "PHPSESSID", Value: "x"}}, 0)
	if err == nil {
		t.Fatal("expected bad acct error")
	}
}

func TestDescribeAnswer(t *testing.T) {
	resp := &http.Response{StatusCode: 403, Header: http.Header{"Cf-Mitigated": {"challenge"}}}
	got := describeAnswer(resp, "<html><title>\n Just a\n moment... </title>")
	if got != "HTTP 403, Cloudflare challenge, Just a moment..." {
		t.Fatalf("answer=%q", got)
	}
	err := automation.AtAnswer(automation.ErrNoCookie, "https://semnew.accesstool.in/analytics/?_gt=secret", got)
	if !errors.Is(err, automation.ErrNoCookie) {
		t.Fatal("the kind of failure must survive")
	}
	if !strings.Contains(err.Error(), "HTTP 403") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("error=%q", err)
	}
}
