package chatgpt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"panel-api/automation"
)

func TestCheckRejectsPreviousAccountAfterEmailChange(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"accessToken":"eyx","user":{"id":"u","email":"old@example.com"}}`))
	}))
	defer srv.Close()
	a, b, c := sessionURL, sessionRefreshURL, homeURL
	defer func() { sessionURL, sessionRefreshURL, homeURL = a, b, c }()
	sessionURL, sessionRefreshURL, homeURL = srv.URL+"/s", srv.URL+"/r", srv.URL+"/"
	cookies := []automation.Cookie{{Name: "__Secure-next-auth.session-token", Value: "v", Domain: ".chatgpt.com", Path: "/"}}
	if ok, _, err := (Recipe{}).Check(WithLoginEmail(context.Background(), "new@example.com"), cookies); ok || err != nil {
		t.Fatalf("old account accepted after the email changed: ok=%v err=%v", ok, err)
	}
	if ok, _, err := (Recipe{}).Check(WithLoginEmail(context.Background(), "old@example.com"), cookies); !ok || err != nil {
		t.Fatalf("same account rejected: ok=%v err=%v", ok, err)
	}
}

func TestChooseWorkspaceWithoutBusiness(t *testing.T) {
	picked := ""
	call := func(method, url string, body []byte, _, _, _, _ string) (int, []byte, error) {
		if method == http.MethodPost {
			picked = string(body)
		}
		return http.StatusOK, []byte(`{"continue_url":"https://chatgpt.com/next"}`), nil
	}
	if next, err := chooseWorkspace("https://auth.openai.com/workspace", map[string]any{}, "", call, nil); next != "" || err != nil || picked != "" {
		t.Fatalf("no workspace list must be skipped: next=%q err=%v", next, err)
	}
	only := map[string]any{"workspaces": []any{map[string]any{"id": "p1", "kind": "personal"}}}
	if next, err := chooseWorkspace("https://auth.openai.com/workspace", only, "", call, nil); next == "" || err != nil || picked != `{"workspace_id":"p1"}` {
		t.Fatalf("personal only: next=%q picked=%s err=%v", next, picked, err)
	}
}
