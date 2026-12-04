package persistence

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

type Database struct{ SQL *sql.DB }

func Open(path string) (*Database, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// One connection also ensures PRAGMAs apply to every operation and transaction.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	d := &Database{SQL: db}
	if err := d.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return d, nil
}

func (d *Database) Close() error { return d.SQL.Close() }

func (d *Database) migrate() error {
	for _, pragma := range []string{"PRAGMA busy_timeout=5000", "PRAGMA journal_mode=WAL", "PRAGMA foreign_keys=ON"} {
		if _, err := d.SQL.Exec(pragma); err != nil {
			return err
		}
	}
	var version int
	err := d.SQL.QueryRow("SELECT version FROM schema_version LIMIT 1").Scan(&version)
	if err == nil && version > 4 {
		return fmt.Errorf("数据库版本 %d 高于当前支持的版本 4", version)
	}
	return d.Transaction(func(tx *sql.Tx) error {
		if _, err := tx.Exec(schema); err != nil {
			return err
		}
		for _, field := range []struct{ name, definition string }{
			{"max_reconnect_attempts", "INTEGER NOT NULL DEFAULT 0"},
			{"multi_connection_mode", "INTEGER NOT NULL DEFAULT 0"},
			{"use_sudo", "INTEGER NOT NULL DEFAULT 0"},
			{"sudo_secret_id", "TEXT"},
		} {
			var exists bool
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('connections') WHERE name=?)", field.name).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				if _, err := tx.Exec("ALTER TABLE connections ADD COLUMN " + field.name + " " + field.definition); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec("UPDATE schema_version SET version=4 WHERE version<4"); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE transfer_history SET state='canceled',updated_at=? WHERE state='running'", Now())
		return err
	})
}

func Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (d *Database) Transaction(fn func(*sql.Tx) error) error {
	tx, err := d.SQL.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *Database) Exec(query string, args ...any) error {
	_, err := d.SQL.Exec(query, args...)
	return err
}

type Row = map[string]any

// Query converts explicitly selected SQL columns to the existing frontend DTOs.
// Callers must never SELECT * from tables containing secret material.
func (d *Database) Query(query string, args ...any) ([]Row, error) {
	rows, err := d.SQL.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	result := []Row{}
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		row := Row{}
		for i, column := range columns {
			value := values[i]
			if bytes, ok := value.([]byte); ok {
				value = string(bytes)
			}
			if strings.HasSuffix(column, "_json") {
				text, ok := value.(string)
				if !ok {
					return nil, fmt.Errorf("invalid JSON column %s", column)
				}
				if err := json.Unmarshal([]byte(text), &value); err != nil {
					return nil, err
				}
				column = strings.TrimSuffix(column, "_json")
			}
			switch column {
			case "deleted", "compression", "auto_reconnect", "multi_connection_mode", "use_sudo", "auto_select", "auto_start", "favorite", "viewed", "enabled":
				number, ok := value.(int64)
				if !ok {
					return nil, fmt.Errorf("invalid boolean column %s", column)
				}
				value = number != 0
			}
			parts := strings.Split(column, "_")
			for j := 1; j < len(parts); j++ {
				parts[j] = strings.ToUpper(parts[j][:1]) + parts[j][1:]
			}
			row[strings.Join(parts, "")] = value
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (d *Database) One(query string, args ...any) (Row, error) {
	rows, err := d.Query(query, args...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errors.New("记录不存在")
	}
	return rows[0], nil
}
