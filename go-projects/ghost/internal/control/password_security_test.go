package control

import (
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
)

func TestPasswordTrustRootsNotMutableThroughSecrets(t *testing.T) {
	for _, key := range []string{
		"GHOST_PASSWORD_HUMAN_PUBLIC_KEY", "GHOST_PASSWORD_HUMAN_PRIVATE_KEY",
		"GHOST_BROWSER_BRIDGE_CREDENTIAL_KEY", "LOCAL_GHOST_SERVER_ADMIN_KEY",
	} {
		if IsGhostProcessEnvKey(key) {
			t.Fatalf("trust root %s writable through service admin API", key)
		}
	}
}

func TestRevokePasswordAccessDropsAllHumanScopes(t *testing.T) {
	sessions := passwordbook.New(time.Minute)
	p := &Plane{passwordSessions: sessions, passwordBroker: passwordbook.NewBroker()}
	keys := []passwordbook.Key{
		{AgentID: "a", TenantID: "t", CollectionID: "c", PrincipalID: "u", SessionID: "one"},
		{AgentID: "a", TenantID: "t", CollectionID: "c", PrincipalID: "u", SessionID: "two"},
		{AgentID: "other", TenantID: "t", CollectionID: "other", PrincipalID: "u", SessionID: "three"},
	}
	for _, key := range keys {
		sessions.Unlock(key, map[string]passwordbook.DEK{"d": make([]byte, 32)}, "d")
	}
	p.RevokePasswordAccess("a")
	for i, key := range keys {
		unlocked, _ := sessions.Status(key)
		if unlocked != (i == 2) {
			t.Fatalf("unexpected unlock state for scope %d", i)
		}
	}
}
