package backend

import (
	"encoding/json"
	"testing"

	"funshell/internal/geoip"
)

func TestMonitorCapabilitiesValidationAndGeoIPSetting(t *testing.T) {
	s := testService(t)
	capabilities := call(t, s, "get_backend_capabilities", nil).(map[string]bool)
	if !capabilities["monitor"] || !capabilities["files"] || !capabilities["tunnels"] {
		t.Fatal("capability rollout mismatch")
	}
	info := call(t, s, "lookup_geo_ip", map[string]any{"ip": "1.1.2.1"}).(geoip.Info)
	if info.Country == nil || *info.Country != "中国" || info.Region == nil || *info.Region != "福建省" {
		t.Fatal("backend geo lookup mismatch")
	}
	settings := s.settings.Get()
	settings.GeoIPEnabled = false
	call(t, s, "save_settings", map[string]any{"settings": settings})
	if _, err := s.Invoke("lookup_geo_ip", json.RawMessage(`{"ip":"8.8.8.8"}`)); err == nil {
		t.Fatal("geo setting was ignored")
	}
	local := call(t, s, "lookup_geo_ip", map[string]any{"ip": "127.0.0.1"}).(geoip.Info)
	if !local.Private {
		t.Fatal("local IP no longer recognized")
	}
	for _, request := range []struct{ command, raw string }{{"terminate_process", `{"sessionId":"none","pid":1}`}, {"get_process_details", `{"pid":0}`}, {"trace_route", `{"target":"x;id","remote":true}`}, {"list_socket_connections", `{"protocol":"raw","addressFamily":"IPv4","localPort":22}`}, {"lookup_geo_ip", `{"ip":"example.com"}`}} {
		if _, err := s.Invoke(request.command, json.RawMessage(request.raw)); err == nil {
			t.Fatal("invalid monitor request accepted")
		}
	}
}
