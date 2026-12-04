package backend

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"strings"

	"funshell/internal/persistence"
	"funshell/internal/security"
	"golang.org/x/crypto/ssh"
)

type storedPrivateKey struct {
	PrivateKey string  `json:"privateKey"`
	Passphrase *string `json:"passphrase"`
}

func (s *Service) keys(command string, a arguments) (any, error) {
	switch command {
	case "list_keys":
		return s.db.Query("SELECT id,name,algorithm,fingerprint,public_key,created_at FROM key_profiles ORDER BY name")
	case "delete_key":
		return nil, s.db.Exec("DELETE FROM key_profiles WHERE id=?", a.ID)
	case "generate_private_key":
		if strings.TrimSpace(a.Name) == "" {
			return nil, errors.New("私钥名称不能为空")
		}
		var key any
		var err error
		switch a.Algorithm {
		case "ed25519":
			_, key, err = ed25519.GenerateKey(rand.Reader)
		case "rsa":
			key, err = rsa.GenerateKey(rand.Reader, 4096)
		default:
			return nil, errors.New("仅支持生成 Ed25519 或 RSA 私钥")
		}
		if err != nil {
			return nil, err
		}
		block, err := ssh.MarshalPrivateKey(key, "")
		if err != nil {
			return nil, err
		}
		encoded := pem.EncodeToMemory(block)
		defer clear(encoded)
		a.PrivateKey, a.Passphrase = string(encoded), nil
	case "import_private_key_file":
		file, err := os.Open(a.Path)
		if err != nil {
			return nil, errors.New("无法打开私钥文件")
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1024*1024 {
			return nil, errors.New("请选择不超过 1 MB 的私钥文件")
		}
		encoded, err := io.ReadAll(io.LimitReader(file, 1024*1024+1))
		defer clear(encoded)
		if err != nil || len(encoded) > 1024*1024 {
			return nil, errors.New("读取私钥文件失败或文件过大")
		}
		a.PrivateKey = string(encoded)
	}
	if strings.TrimSpace(a.Name) == "" || len(a.PrivateKey) == 0 || len(a.PrivateKey) > 1024*1024 {
		return nil, errors.New("私钥名称不能为空，内容必须在 1 MB 以内")
	}
	encoded := []byte(a.PrivateKey)
	defer clear(encoded)
	var signer ssh.Signer
	var err error
	if a.Passphrase != nil && *a.Passphrase != "" {
		passphrase := []byte(*a.Passphrase)
		signer, err = ssh.ParsePrivateKeyWithPassphrase(encoded, passphrase)
		clear(passphrase)
	} else {
		signer, err = ssh.ParsePrivateKey(encoded)
	}
	if err != nil {
		return nil, errors.New("私钥格式或口令错误")
	}
	public := signer.PublicKey()
	stored, err := json.Marshal(storedPrivateKey{a.PrivateKey, a.Passphrase})
	if err != nil {
		return nil, err
	}
	defer clear(stored)
	record, err := s.vault.Encrypt("", "ssh_private_key", stored)
	if err != nil {
		return nil, err
	}
	id, created := idOrNew(""), persistence.Now()
	err = s.db.Transaction(func(tx *sql.Tx) error {
		if err := security.SaveSecret(tx, record); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO key_profiles(id,name,algorithm,fingerprint,public_key,secret_id,created_at) VALUES(?,?,?,?,?,?,?)", id, strings.TrimSpace(a.Name), public.Type(), ssh.FingerprintSHA256(public), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public))), record.ID, created)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.db.One("SELECT id,name,algorithm,fingerprint,public_key,created_at FROM key_profiles WHERE id=?", id)
}
