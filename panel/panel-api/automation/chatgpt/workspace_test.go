package chatgpt

import (
	"encoding/base64"
	"testing"

	"panel-api/automation"
)

func TestPlanFromToken(t *testing.T) {
	body := base64.RawURLEncoding.EncodeToString([]byte(`{"https://api.openai.com/auth":{"chatgpt_plan_type":"Team"}}`))
	if got := planFromToken("h." + body + ".s"); got != "team" {
		t.Fatalf("plan = %q", got)
	}
	if got := planFromToken("not-a-token"); got != "" {
		t.Fatalf("plan = %q", got)
	}
}

func TestOnPersonalWorkspace(t *testing.T) {
	if !onPersonalWorkspace([]automation.Cookie{{Name: "_account", Value: "personal"}}) {
		t.Fatal("personal workspace not detected")
	}
	if onPersonalWorkspace([]automation.Cookie{{Name: "_account", Value: "218a21aa"}}) {
		t.Fatal("team workspace treated as personal")
	}
}
