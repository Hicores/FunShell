package backend

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"funshell/internal/persistence"
	"funshell/internal/portable"
)

func TestPendingSSHDoesNotBlockSettingsDisconnectOrShutdown(t *testing.T) {
	s := testService(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			accepted <- conn
		}
	}()
	profile := call(t, s, "save_connection", map[string]any{"input": map[string]any{
		"name": "Waiting", "host": "127.0.0.1", "port": listener.Addr().(*net.TCPAddr).Port, "username": "test", "authMethod": "password", "password": "synthetic", "connectTimeoutSeconds": 30,
	}}).(persistence.Row)
	request, _ := json.Marshal(map[string]any{"connectionId": profile["id"], "requestedSessionId": "pending"})
	done := make(chan error, 1)
	go func() { _, err := s.InvokeContext(context.Background(), "connect_session", request); done <- err }()
	select {
	case socket := <-accepted:
		defer socket.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("SSH handshake did not start")
	}
	settingsDone := make(chan struct{})
	go func() { _, _ = s.Invoke("get_settings", nil); close(settingsDone) }()
	select {
	case <-settingsDone:
	case <-time.After(time.Second):
		t.Fatal("SSH handshake held the configuration lock")
	}
	call(t, s, "disconnect_session", map[string]any{"sessionId": "pending"})
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled SSH connected")
		}
	case <-time.After(time.Second):
		t.Fatal("disconnect did not cancel the handshake")
	}
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
}

func testService(t *testing.T) *Service {
	t.Helper()
	paths, err := portable.At(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.ServiceShutdown() })
	return s
}

func call(t *testing.T, s *Service, command string, args any) any {
	t.Helper()
	encoded, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	value, err := s.Invoke(command, encoded)
	if err != nil {
		t.Fatalf("%s: %v", command, err)
	}
	return value
}

func TestConnectionCredentialUpdatesAreAtomicAndNeverExposePlaintext(t *testing.T) {
	s := testService(t)
	input := map[string]any{"name": "Test", "host": "localhost", "port": 22, "username": "test", "authMethod": "password", "password": "synthetic password", "multiConnectionMode": true, "useSudo": true, "sudoPassword": "synthetic sudo"}
	saved := call(t, s, "save_connection", map[string]any{"input": input}).(persistence.Row)
	encoded, _ := json.Marshal(saved)
	if strings.Contains(string(encoded), "synthetic") || saved["multiConnectionMode"] != true || saved["useSudo"] != true {
		t.Fatal("connection DTO leaked a password or changed flags")
	}
	id, secretID, sudoID := saved["id"], saved["secretId"], saved["sudoSecretId"]
	input["id"], input["name"], input["password"] = id, "Renamed", ""
	delete(input, "sudoPassword")
	updated := call(t, s, "save_connection", map[string]any{"input": input}).(persistence.Row)
	if updated["secretId"] != secretID || updated["sudoSecretId"] != sudoID || updated["createdAt"] != saved["createdAt"] {
		t.Fatal("editing without passwords replaced credentials or creation time")
	}
	// The secret update must roll back if the connection's foreign key is invalid.
	input["folderId"], input["password"] = "missing-folder", "replacement that must roll back"
	raw, _ := json.Marshal(map[string]any{"input": input})
	if _, err := s.Invoke("save_connection", raw); err == nil {
		t.Fatal("invalid folder was accepted")
	}
	secret, err := s.vault.Reveal(secretID.(string))
	defer clear(secret)
	if err != nil || string(secret) != "synthetic password" {
		t.Fatal("failed connection update changed the stored secret")
	}
	listed := call(t, s, "list_connections", nil).([]persistence.Row)
	if len(listed) != 1 || listed[0]["name"] != "Renamed" {
		t.Fatal("failed update changed connection data")
	}
}

func TestFolderMoveDeleteAndRestorePreserveProfiles(t *testing.T) {
	s := testService(t)
	folder := call(t, s, "save_folder", map[string]any{"folder": map[string]any{"name": "Group"}}).(folderInput)
	saved := call(t, s, "save_connection", map[string]any{"input": map[string]any{"name": "Server", "host": "127.0.0.1", "port": 22, "username": "test", "authMethod": "password"}}).(persistence.Row)
	call(t, s, "move_connection", map[string]any{"id": saved["id"], "folderId": folder.ID})
	call(t, s, "delete_folder", map[string]any{"id": folder.ID})
	if len(call(t, s, "list_connections", nil).([]persistence.Row)) != 0 {
		t.Fatal("folder deletion did not hide members")
	}
	if len(call(t, s, "list_connections", map[string]any{"includeDeleted": true}).([]persistence.Row)) != 1 {
		t.Fatal("soft delete removed connection")
	}
	call(t, s, "delete_folder", map[string]any{"id": folder.ID, "deleted": false})
	if len(call(t, s, "list_connections", nil).([]persistence.Row)) != 1 {
		t.Fatal("folder restoration did not restore members")
	}
}

func TestHistoryDeduplicatesMultilineCommandsAndKeepsFavorites(t *testing.T) {
	s := testService(t)
	call(t, s, "record_command_history", map[string]any{"connectionId": "a", "command": "printf a\r\nprintf b\r\n"})
	first := call(t, s, "list_command_history", nil).([]persistence.Row)[0]
	call(t, s, "set_command_favorite", map[string]any{"id": first["id"], "favorite": true})
	call(t, s, "record_command_history", map[string]any{"connectionId": "b", "command": "hostname"})
	call(t, s, "record_command_history", map[string]any{"connectionId": "a", "command": "printf a\nprintf b"})
	all := call(t, s, "list_command_history", nil).([]persistence.Row)
	if len(all) != 2 || all[0]["id"] != first["id"] || all[0]["favorite"] != true || all[0]["command"] != "printf a\nprintf b" {
		t.Fatalf("history lost multiline content, identity, favorite, or recency: first=%v, history=%v", first, all)
	}
	call(t, s, "clear_command_history", nil)
	if len(call(t, s, "list_command_history", nil).([]persistence.Row)) != 1 {
		t.Fatal("clear removed favorite or retained ordinary history")
	}
}

func TestKeyGenerationAndEncryptedStorage(t *testing.T) {
	s := testService(t)
	key := call(t, s, "generate_private_key", map[string]any{"name": "Test key", "algorithm": "ed25519"}).(persistence.Row)
	encoded, _ := json.Marshal(key)
	if strings.Contains(string(encoded), "PRIVATE KEY") || key["algorithm"] != "ssh-ed25519" || !strings.HasPrefix(key["fingerprint"].(string), "SHA256:") {
		t.Fatal("key DTO includes private material or invalid fingerprint")
	}
	var secretID string
	if err := s.db.SQL.QueryRow("SELECT secret_id FROM key_profiles WHERE id=?", key["id"]).Scan(&secretID); err != nil {
		t.Fatal(err)
	}
	plaintext, err := s.vault.Reveal(secretID)
	defer clear(plaintext)
	if err != nil {
		t.Fatal(err)
	}
	var stored storedPrivateKey
	if err := json.Unmarshal(plaintext, &stored); err != nil || !strings.HasPrefix(stored.PrivateKey, "-----BEGIN OPENSSH PRIVATE KEY-----") {
		t.Fatal("stored key is incompatible with the Rust JSON format")
	}
	imported := call(t, s, "import_private_key", map[string]any{"name": "Imported", "privateKey": stored.PrivateKey}).(persistence.Row)
	if imported["fingerprint"] != key["fingerprint"] {
		t.Fatal("import changed public key")
	}
}

func TestStartupQueriesReturnArraysAndUnsupportedCommandsReject(t *testing.T) {
	s := testService(t)
	for _, command := range []string{"list_connections", "list_folders", "list_keys", "list_proxies", "list_routes", "list_tunnel_profiles", "list_tunnel_statuses", "list_command_history", "list_command_presets", "list_transfer_history"} {
		encoded, err := json.Marshal(call(t, s, command, nil))
		if err != nil || string(encoded) != "[]" {
			t.Fatalf("%s did not return an empty array", command)
		}
	}
	if _, err := s.Invoke("unimplemented_command", json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "尚未迁移") {
		t.Fatal("unported command did not explicitly reject")
	}
	if _, err := s.Invoke("save_connection", json.RawMessage(`{"input":{"password":123}}`)); err == nil || strings.Contains(err.Error(), "123") {
		t.Fatal("malformed credentials were accepted or echoed")
	}
}

// Opt-in verification uses only a closed, consistent Rust database snapshot.
// It mutates a temporary copy, never the source or the user's running database.
func TestRustDatabaseCompatibility(t *testing.T) {
	path := os.Getenv("FUNSHELL_COMPAT_DATABASE")
	if path == "" {
		t.Skip("set FUNSHELL_COMPAT_DATABASE to an offline Rust database snapshot")
	}
	paths, err := portable.At(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(data)
	if err := os.WriteFile(paths.Database, data, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(paths)
	if err != nil {
		t.Fatal("Go could not open a copy of the Rust database")
	}
	defer s.ServiceShutdown()
	var integrity string
	if err := s.db.SQL.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatal("copied database integrity check failed")
	}
	var connections, folders int
	if err := s.db.SQL.QueryRow("SELECT COUNT(*) FROM connections").Scan(&connections); err != nil {
		t.Fatal(err)
	}
	if err := s.db.SQL.QueryRow("SELECT COUNT(*) FROM folders").Scan(&folders); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"list_connections", "list_folders", "list_keys", "list_proxies", "list_routes", "list_tunnel_profiles", "list_command_history", "list_command_presets", "list_transfer_history"} {
		call(t, s, command, nil)
	}
	rows, err := s.db.Query("SELECT id FROM secrets")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		plaintext, err := s.vault.Reveal(row["id"].(string))
		if err != nil {
			t.Fatal("Go could not decrypt an existing Rust credential")
		}
		clear(plaintext)
	}
	t.Logf("Offline copy verified: %d connections, %d folders, %d decryptable credentials", connections, folders, len(rows))
	// The settings file is deliberately supplied separately, never inferred from a live directory.
	if settingsPath := os.Getenv("FUNSHELL_COMPAT_SETTINGS"); settingsPath != "" {
		settingsData, err := os.ReadFile(settingsPath)
		if err != nil {
			t.Fatal("could not read the Rust settings snapshot")
		}
		copiedSettings := filepath.Join(paths.Config, "rust-settings.json")
		if err := os.WriteFile(copiedSettings, settingsData, 0600); err != nil {
			t.Fatal(err)
		}
		settings, err := portable.LoadSettings(copiedSettings)
		if err != nil {
			t.Fatal("Go could not parse the Rust settings snapshot")
		}
		if _, err := s.settings.Save(settings.Get()); err != nil {
			t.Fatal(err)
		}
		if _, err := portable.LoadSettings(filepath.Join(paths.Config, "settings.json")); err != nil {
			t.Fatal(err)
		}
	}
}
