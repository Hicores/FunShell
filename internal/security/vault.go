package security

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"slices"
	"sync"
	"unicode/utf8"

	"funshell/internal/persistence"
	"github.com/google/uuid"
)

const checkValue = "funshell-vault-check-v1"

type VaultStatus struct {
	Mode        string `json:"mode"`
	Initialized bool   `json:"initialized"`
	Unlocked    bool   `json:"unlocked"`
}

// Secret has no JSON representation and must never be returned through IPC.
type Secret struct {
	ID         string `json:"-"`
	Kind       string `json:"-"`
	Mode       string `json:"-"`
	Nonce      []byte `json:"-"`
	Ciphertext []byte `json:"-"`
}

type Vault struct {
	mu   sync.Mutex
	db   *persistence.Database
	mode string
	key  []byte
}

func NewVault(db *persistence.Database) (*Vault, error) {
	value, err := metadata(db, "mode")
	if err != nil {
		return nil, err
	}
	v := &Vault{db: db, mode: string(value)}
	if len(value) == 0 {
		v.mode = "dpapi"
		if err := db.Transaction(func(tx *sql.Tx) error { return setMetadata(tx, map[string][]byte{"mode": []byte(v.mode)}) }); err != nil {
			return nil, err
		}
	}
	if v.mode != "dpapi" && v.mode != "master_password" {
		return nil, errors.New("未知的保险库模式")
	}
	if v.mode == "master_password" {
		wrapped, err := metadata(db, "dpapi_wrapped_key")
		if err != nil {
			return nil, err
		}
		if len(wrapped) > 0 {
			key, err := dpapi(wrapped, false)
			if err == nil && len(key) == 32 {
				v.key = key
			} else {
				wipe(key) // Another Windows user must still be able to start and unlock manually.
			}
		}
	}
	return v, nil
}

func metadata(db *persistence.Database, key string) ([]byte, error) {
	var value []byte
	err := db.SQL.QueryRow("SELECT value FROM vault_meta WHERE key=?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return value, err
}

func setMetadata(tx *sql.Tx, values map[string][]byte) error {
	for key, value := range values {
		if _, err := tx.Exec("INSERT INTO vault_meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, value); err != nil {
			return err
		}
	}
	return nil
}

func (v *Vault) Status() (VaultStatus, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	salt, err := metadata(v.db, "master_salt")
	return VaultStatus{v.mode, len(salt) > 0, v.mode == "dpapi" || len(v.key) == 32}, err
}

func (v *Vault) Lock() {
	v.mu.Lock()
	defer v.mu.Unlock()
	wipe(v.key)
	v.key = nil
}

func (v *Vault) Initialize(password string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.initialize(password)
}

func (v *Vault) initialize(password string) error {
	if utf8.RuneCountInString(password) < 9 {
		return errors.New("主密码至少需要 9 个字符")
	}
	existing, err := metadata(v.db, "master_salt")
	if err != nil {
		return err
	}
	if len(existing) != 0 {
		return errors.New("主密码保险库已经初始化")
	}
	salt := make([]byte, 16)
	key := make([]byte, 32)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	if _, err := rand.Read(key); err != nil {
		return err
	}
	defer wipe(key)
	passwordKey := deriveKey(password, salt)
	defer wipe(passwordKey)
	checkNonce, check, err := encrypt(passwordKey, []byte(checkValue))
	if err != nil {
		return err
	}
	nonce, wrapped, err := encrypt(passwordKey, key)
	if err != nil {
		return err
	}
	dpapiKey, err := dpapi(key, true)
	if err != nil {
		return err
	}
	err = v.db.Transaction(func(tx *sql.Tx) error {
		return setMetadata(tx, map[string][]byte{"master_salt": salt, "master_nonce": checkNonce, "master_check": check, "master_wrapped_key_nonce": nonce, "master_wrapped_key": wrapped, "dpapi_wrapped_key": dpapiKey})
	})
	if err == nil {
		wipe(v.key)
		v.key = slices.Clone(key)
	}
	return err
}

func (v *Vault) Unlock(password string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.unlock(password)
}

func (v *Vault) unlock(password string) error {
	if utf8.RuneCountInString(password) < 9 {
		return errors.New("主密码至少需要 9 个字符")
	}
	meta := map[string][]byte{}
	for _, name := range []string{"master_salt", "master_wrapped_key_nonce", "master_wrapped_key", "master_nonce", "master_check"} {
		value, err := metadata(v.db, name)
		if err != nil {
			return err
		}
		meta[name] = value
	}
	if len(meta["master_salt"]) == 0 {
		return errors.New("主密码保险库尚未初始化")
	}
	passwordKey := deriveKey(password, meta["master_salt"])
	defer wipe(passwordKey)
	var key []byte
	var err error
	legacy := len(meta["master_wrapped_key"]) == 0 && len(meta["master_wrapped_key_nonce"]) == 0
	if legacy {
		check, err := decrypt(passwordKey, meta["master_nonce"], meta["master_check"])
		if err != nil || string(check) != checkValue {
			wipe(check)
			return errors.New("主密码错误或凭据损坏")
		}
		wipe(check)
		key = slices.Clone(passwordKey)
	} else {
		key, err = decrypt(passwordKey, meta["master_wrapped_key_nonce"], meta["master_wrapped_key"])
		if err != nil {
			return err
		}
	}
	defer wipe(key)
	if len(key) != 32 {
		return errors.New("保险库密钥长度错误")
	}
	dpapiKey, err := dpapi(key, true)
	if err != nil {
		return err
	}
	updates := map[string][]byte{"dpapi_wrapped_key": dpapiKey}
	if legacy {
		nonce, wrapped, err := encrypt(passwordKey, key)
		if err != nil {
			return err
		}
		updates["master_wrapped_key_nonce"], updates["master_wrapped_key"] = nonce, wrapped
	}
	if err := v.db.Transaction(func(tx *sql.Tx) error { return setMetadata(tx, updates) }); err != nil {
		return err
	}
	wipe(v.key)
	v.key = slices.Clone(key)
	return nil
}

func (v *Vault) Encrypt(id, kind string, plaintext []byte) (Secret, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.encrypt(id, kind, plaintext, v.mode)
}

func (v *Vault) encrypt(id, kind string, plaintext []byte, mode string) (Secret, error) {
	if id == "" {
		id = uuid.NewString()
	}
	record := Secret{ID: id, Kind: kind, Mode: mode}
	var err error
	if mode == "dpapi" {
		record.Ciphertext, err = dpapi(plaintext, true)
	} else if len(v.key) != 32 {
		err = errors.New("保险库已锁定")
	} else {
		record.Nonce, record.Ciphertext, err = encrypt(v.key, plaintext)
	}
	return record, err
}

func SaveSecret(tx *sql.Tx, record Secret) error {
	now := persistence.Now()
	_, err := tx.Exec(`INSERT INTO secrets(id,kind,mode,nonce,ciphertext,created_at,updated_at) VALUES(?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET kind=excluded.kind,mode=excluded.mode,nonce=excluded.nonce,ciphertext=excluded.ciphertext,updated_at=excluded.updated_at`, record.ID, record.Kind, record.Mode, record.Nonce, record.Ciphertext, now, now)
	return err
}

func (v *Vault) decrypt(record Secret) ([]byte, error) {
	if record.Mode == "dpapi" {
		return dpapi(record.Ciphertext, false)
	}
	if record.Mode != "master_password" || len(v.key) != 32 {
		return nil, errors.New("保险库已锁定或凭据模式无效")
	}
	return decrypt(v.key, record.Nonce, record.Ciphertext)
}

func (v *Vault) Reveal(id string) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	var record Secret
	err := v.db.SQL.QueryRow("SELECT id,kind,mode,nonce,ciphertext FROM secrets WHERE id=?", id).Scan(&record.ID, &record.Kind, &record.Mode, &record.Nonce, &record.Ciphertext)
	if err != nil {
		return nil, errors.New("凭据不存在或无法读取")
	}
	return v.decrypt(record)
}

func (v *Vault) ChangeMode(target, password string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if target != "dpapi" && target != "master_password" {
		return errors.New("无效的保险库模式")
	}
	if target == v.mode {
		return nil
	}
	if target == "master_password" {
		salt, err := metadata(v.db, "master_salt")
		if err != nil {
			return err
		}
		if len(salt) == 0 {
			if err := v.initialize(password); err != nil {
				return err
			}
		} else if len(v.key) != 32 {
			if err := v.unlock(password); err != nil {
				return err
			}
		}
	}
	// Transform and persist everything in one SQL transaction. Failed mode changes
	// cannot leave half the records encrypted under a different mode.
	err := v.db.Transaction(func(tx *sql.Tx) error {
		rows, err := tx.Query("SELECT id,kind,mode,nonce,ciphertext FROM secrets")
		if err != nil {
			return err
		}
		records := []Secret{}
		for rows.Next() {
			var record Secret
			if err := rows.Scan(&record.ID, &record.Kind, &record.Mode, &record.Nonce, &record.Ciphertext); err != nil {
				rows.Close()
				return err
			}
			records = append(records, record)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, record := range records {
			plaintext, err := v.decrypt(record)
			if err != nil {
				return err
			}
			migrated, err := v.encrypt(record.ID, record.Kind, plaintext, target)
			wipe(plaintext)
			if err != nil {
				return err
			}
			if err := SaveSecret(tx, migrated); err != nil {
				return err
			}
		}
		return setMetadata(tx, map[string][]byte{"mode": []byte(target)})
	})
	if err != nil {
		return err
	}
	v.mode = target
	if target == "dpapi" {
		wipe(v.key)
		v.key = nil
	}
	return nil
}
