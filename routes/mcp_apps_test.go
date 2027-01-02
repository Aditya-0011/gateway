package routes

import (
	"net/http"
	"strings"
	"testing"

	"gateway/db"

	"github.com/Aditya-0011/infra-common/contracts/go/auth"
)

func TestMCPAppsForConsole(t *testing.T) {
	a := newOAuthApp(t)

	_, session := a.console(t, http.MethodGet, "/session", nil)
	if apps, _ := session["mcp_apps"].([]any); len(apps) != 1 || apps[0] != "folio" {
		t.Fatalf("session mcp_apps = %v", session["mcp_apps"])
	}

	res, out := a.console(t, http.MethodGet, "/tokens/apps", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("apps: %d %v", res.StatusCode, out)
	}
	apps := out["apps"].([]any)
	folio := apps[0].(map[string]any)
	if len(apps) != 1 || folio["name"] != "folio" || folio["url"] != a.base+"/mcp" || folio["folders"] != true {
		t.Fatalf("apps = %v", apps)
	}
	scopes := folio["scopes"].([]any)
	publish := scopes[len(scopes)-1].(map[string]any)
	if len(scopes) != 5 || publish["value"] != "folio.publish" || publish["available"] != false || publish["missing"] != "Your account can't publish notes" {
		t.Fatalf("scopes = %v", scopes)
	}
	if read := scopes[0].(map[string]any); read["available"] != true || read["label"] != "Read" {
		t.Fatalf("read = %v", read)
	}

	res, _ = a.console(t, http.MethodPost, "/tokens/add", map[string]any{"name": "T", "scopes": []string{"wallet.read"}, "folders": []string{}, "expires_in_days": 30})
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("unknown permission: %d", res.StatusCode)
	}
}

func TestMCPAppsNeedAnApp(t *testing.T) {
	a := newOAuthApp(t)
	a.auth.identity = &auth.Identity{UserId: a.auth.identity.GetUserId() + 1, Role: auth.Role_ROLE_TENANT, Projects: []string{"manager"}}
	cookie, _, err := a.store.CreateSession(t.Context(), int(a.auth.identity.GetUserId()), db.SessionMeta{IP: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	a.cookie = cookie

	_, session := a.console(t, http.MethodGet, "/session", nil)
	if apps, ok := session["mcp_apps"].([]any); !ok || len(apps) != 0 {
		t.Fatalf("session mcp_apps = %v", session["mcp_apps"])
	}
	if res, _ := a.console(t, http.MethodGet, "/tokens/apps", nil); res.StatusCode != http.StatusForbidden {
		t.Fatalf("apps without any MCP app: %d", res.StatusCode)
	}
}

func TestMCPRefusesTokensWithoutItsScopes(t *testing.T) {
	a := newOAuthApp(t)
	a.auth.mu.Lock()
	a.auth.tokens["other"] = &auth.AccessTokenIdentity{TokenId: 3, Scopes: []string{"wallet.read"}, Identity: a.auth.identity}
	a.auth.mu.Unlock()

	res, _ := a.do(t, http.MethodPost, "/mcp", "application/json", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		map[string]string{"Authorization": "Bearer other", "Accept": "application/json, text/event-stream"})
	challenge := res.Header.Get("WWW-Authenticate")
	if res.StatusCode != http.StatusForbidden || !strings.Contains(challenge, `error="insufficient_scope"`) || !strings.Contains(challenge, `scope="folio.read"`) {
		t.Fatalf("status %d, challenge %q", res.StatusCode, challenge)
	}
}
