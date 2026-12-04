package persistence

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestUpgradesLegacyRustSchemaWithoutLosingData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.Exec(`CREATE TABLE schema_version(version INTEGER NOT NULL); INSERT INTO schema_version VALUES(1);
CREATE TABLE connections(id TEXT PRIMARY KEY,name TEXT); INSERT INTO connections VALUES('original','keep me')`)
	if err != nil {
		t.Fatal(err)
	}
	legacy.Close()
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.SQL.QueryRow("SELECT version FROM schema_version").Scan(&version); err != nil || version != 4 {
		t.Fatal("schema did not migrate to version 4")
	}
	var name string
	var reconnect, multi, sudo int
	var secret sql.NullString
	err = db.SQL.QueryRow("SELECT name,max_reconnect_attempts,multi_connection_mode,use_sudo,sudo_secret_id FROM connections WHERE id='original'").Scan(&name, &reconnect, &multi, &sudo, &secret)
	if err != nil || name != "keep me" || reconnect != 0 || multi != 0 || sudo != 0 || secret.Valid {
		t.Fatal("legacy data or new defaults changed")
	}
	if err := db.Exec("INSERT INTO transfer_history VALUES('t','s','upload','source','destination',10,100,'running','2026-01-01',0)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	row, err := reopened.One("SELECT state,viewed FROM transfer_history WHERE task_id='t'")
	if err != nil || row["state"] != "canceled" || row["viewed"] != false {
		t.Fatal("interrupted transfer recovery failed")
	}
}

func TestRejectsFutureSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "future.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE schema_version(version INTEGER NOT NULL); INSERT INTO schema_version VALUES(100)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if opened, err := Open(path); err == nil {
		opened.Close()
		t.Fatal("future schema was modified")
	}
}
