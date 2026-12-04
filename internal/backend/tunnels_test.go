package backend

import (
	"encoding/json"
	"testing"

	"funshell/internal/persistence"
	"funshell/internal/tunnel"
)

func TestTunnelProfilesValidationAndPortablePersistence(t *testing.T) {
	s := testService(t)
	connection := call(t, s, "save_connection", map[string]any{"input": map[string]any{"name": "Test", "host": "127.0.0.1", "port": 22, "username": "test", "authMethod": "password", "password": "synthetic"}}).(persistence.Row)["id"].(string)
	host, port := "127.0.0.1", 80
	p := tunnel.Profile{ConnectionID: connection, Name: "Forward", Kind: "local", BindHost: host, TargetHost: &host, TargetPort: &port, AutoStart: true}
	stored := call(t, s, "save_tunnel_profile", map[string]any{"profile": p}).(tunnel.Profile)
	if stored.ID == "" || !stored.AutoStart {
		t.Fatal("profile save lost fields")
	}
	profiles := call(t, s, "list_tunnel_profiles", nil).([]tunnel.Profile)
	if len(profiles) != 1 || profiles[0].ID != stored.ID || *profiles[0].TargetPort != 80 {
		t.Fatal("portable profile did not round trip")
	}
	for _, change := range []func(*tunnel.Profile){
		func(p *tunnel.Profile) { p.Kind = "invalid" }, func(p *tunnel.Profile) { p.BindPort = 65536 }, func(p *tunnel.Profile) { p.BindPort = -1 },
		func(p *tunnel.Profile) { p.TargetHost = nil }, func(p *tunnel.Profile) { p.TargetPort = nil }, func(p *tunnel.Profile) { p.BindHost = "host\nname" },
	} {
		invalid := stored
		change(&invalid)
		raw, _ := json.Marshal(map[string]any{"profile": invalid})
		if _, err := s.Invoke("save_tunnel_profile", raw); err == nil {
			t.Fatal("invalid tunnel profile accepted")
		}
	}
	for _, args := range []map[string]any{{"profileId": stored.ID, "sessionId": "missing"}, {"profileId": "missing", "sessionId": "missing"}} {
		raw, _ := json.Marshal(args)
		if _, err := s.Invoke("start_tunnel", raw); err == nil {
			t.Fatal("start accepted missing resources")
		}
	}
	call(t, s, "stop_tunnel", map[string]any{"profileId": stored.ID})
	call(t, s, "delete_tunnel_profile", map[string]any{"id": stored.ID})
	if rows := call(t, s, "list_tunnel_profiles", nil).([]tunnel.Profile); len(rows) != 0 {
		t.Fatal("profile not deleted")
	}
	if statuses := call(t, s, "list_tunnel_statuses", nil).([]tunnel.Runtime); len(statuses) != 0 {
		t.Fatal("unexpected active tunnels")
	}
}
