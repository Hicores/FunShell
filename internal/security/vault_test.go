package security

import (
	"bytes"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"funshell/internal/persistence"
)

func TestRustCryptoFormatVector(t *testing.T) {
	data, err := os.ReadFile("../../tests/fixtures/vault-format.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture map[string]string
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	decode := func(name string) []byte {
		value, err := hex.DecodeString(fixture[name])
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	key := deriveKey(fixture["password"], decode("saltHex"))
	defer wipe(key)
	if !bytes.Equal(key, decode("derivedKeyHex")) {
		t.Fatal("Argon2id output differs from Rust")
	}
	value, err := decrypt(key, decode("nonceHex"), decode("ciphertextHex"))
	defer wipe(value)
	if err != nil || string(value) != fixture["plaintext"] {
		t.Fatal("AES-GCM format differs from Rust")
	}
}

func newTestVault(t *testing.T) (*Vault, *persistence.Database) {
	t.Helper()
	db, err := persistence.Open(filepath.Join(t.TempDir(), "vault.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	v, err := NewVault(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.Lock)
	return v, db
}

func storeTestSecret(t *testing.T, v *Vault, db *persistence.Database, id string) {
	t.Helper()
	record, err := v.Encrypt(id, "test", []byte("synthetic portable value"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(func(tx *sql.Tx) error { return SaveSecret(tx, record) }); err != nil {
		t.Fatal(err)
	}
}

func assertSecret(t *testing.T, v *Vault, id string) {
	t.Helper()
	value, err := v.Reveal(id)
	defer wipe(value)
	if err != nil || !bytes.Equal(value, []byte("synthetic portable value")) {
		t.Fatal("secret round trip failed")
	}
}

func TestDPAPIMasterPasswordAndRebinding(t *testing.T) {
	v, db := newTestVault(t)
	storeTestSecret(t, v, db, "test")
	assertSecret(t, v, "test")
	if err := v.ChangeMode("master_password", "test master password"); err != nil {
		t.Fatal(err)
	}
	v.Lock()
	if _, err := v.Reveal("test"); err == nil {
		t.Fatal("locked vault revealed a secret")
	}
	if err := v.Unlock("wrong test password"); err == nil {
		t.Fatal("wrong password unlocked the vault")
	}
	if err := v.Unlock("test master password"); err != nil {
		t.Fatal(err)
	}
	assertSecret(t, v, "test")
	// A fresh service must automatically unwrap the random vault key for this user.
	reopened, err := NewVault(db)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Lock()
	assertSecret(t, reopened, "test")
	if err := db.Transaction(func(tx *sql.Tx) error {
		return setMetadata(tx, map[string][]byte{"dpapi_wrapped_key": []byte("different Windows account")})
	}); err != nil {
		t.Fatal(err)
	}
	moved, err := NewVault(db)
	if err != nil {
		t.Fatal("DPAPI failure prevented startup")
	}
	defer moved.Lock()
	status, err := moved.Status()
	if err != nil || status.Unlocked {
		t.Fatal("invalid DPAPI wrapper did not keep vault locked")
	}
	if err := moved.Unlock("test master password"); err != nil {
		t.Fatal(err)
	}
	assertSecret(t, moved, "test")
	rebound, err := NewVault(db)
	if err != nil {
		t.Fatal(err)
	}
	defer rebound.Lock()
	assertSecret(t, rebound, "test")
	if err := rebound.ChangeMode("dpapi", ""); err != nil {
		t.Fatal(err)
	}
	assertSecret(t, rebound, "test")
}

func TestLegacyDirectDerivedKeyUpgrade(t *testing.T) {
	_, db := newTestVault(t)
	salt := []byte("0123456789abcdef")
	key := deriveKey("legacy test password", salt)
	defer wipe(key)
	checkNonce, check, err := encrypt(key, []byte(checkValue))
	if err != nil {
		t.Fatal(err)
	}
	nonce, ciphertext, err := encrypt(key, []byte("synthetic portable value"))
	if err != nil {
		t.Fatal(err)
	}
	err = db.Transaction(func(tx *sql.Tx) error {
		if err := setMetadata(tx, map[string][]byte{"mode": []byte("master_password"), "master_salt": salt, "master_nonce": checkNonce, "master_check": check}); err != nil {
			return err
		}
		return SaveSecret(tx, Secret{ID: "legacy", Kind: "test", Mode: "master_password", Nonce: nonce, Ciphertext: ciphertext})
	})
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewVault(db)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Lock()
	if err := v.Unlock("legacy test password"); err != nil {
		t.Fatal(err)
	}
	assertSecret(t, v, "legacy")
	wrapped, err := metadata(db, "master_wrapped_key")
	if err != nil || len(wrapped) == 0 {
		t.Fatal("legacy wrapper was not upgraded")
	}
	reopened, err := NewVault(db)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Lock()
	assertSecret(t, reopened, "legacy")
}

func TestModeChangeRollsBackEveryRecordOnCorruption(t *testing.T) {
	v, db := newTestVault(t)
	storeTestSecret(t, v, db, "a-valid")
	storeTestSecret(t, v, db, "z-corrupt")
	if err := db.Exec("UPDATE secrets SET ciphertext=? WHERE id='z-corrupt'", []byte("corrupt DPAPI data")); err != nil {
		t.Fatal(err)
	}
	if err := v.ChangeMode("master_password", "test master password"); err == nil {
		t.Fatal("corrupt data migrated successfully")
	}
	var changed int
	if err := db.SQL.QueryRow("SELECT count(*) FROM secrets WHERE mode<>'dpapi'").Scan(&changed); err != nil || changed != 0 {
		t.Fatal("failed migration left partially converted secrets")
	}
	status, _ := v.Status()
	if status.Mode != "dpapi" {
		t.Fatal("failed migration changed active mode")
	}
	assertSecret(t, v, "a-valid")
}
