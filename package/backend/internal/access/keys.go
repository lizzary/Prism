package access

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"slices"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
	"prism/internal/store"
)

type Permissions map[string]map[string]bool

var actions = map[string][]string{
	"group":      {"query", "edit", "delete"},
	"colorGroup": {"query", "create", "edit", "delete"},
	"file":       {"query", "create", "edit", "delete"},
}

type Scope struct {
	GroupIDs []string `json:"groupIds"`
	Future   bool     `json:"future"`
}
type Key struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	Last4        string      `json:"last4"`
	CreatedAt    string      `json:"createdAt"`
	LastUsedAt   *string     `json:"lastUsedAt"`
	Scope        Scope       `json:"scope"`
	Permissions  Permissions `json:"permissions"`
	UsageUpdated bool        `json:"-"`
}

func (k Key) Allows(permission string) bool {
	category, action, _ := strings.Cut(permission, ".")
	return k.Permissions[category][action]
}
func (k Key) Contains(group string) bool { return slices.Contains(k.Scope.GroupIDs, group) }

type KeyInput struct {
	Name        *string      `json:"name"`
	Scope       *Scope       `json:"scope"`
	Permissions *Permissions `json:"permissions"`
}
type Issued struct {
	Key    Key    `json:"key"`
	Secret string `json:"secret"`
}

func digest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

var errKeyMissing = &Error{"notFound", "id", "Key not found."}

func invalid(field string) error {
	return &Error{"invalid", field, "Invalid or missing " + field + "."}
}

func readKeys(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]Key, error) {
	rows, err := tx.QueryContext(ctx, `SELECT k.id,k.name,k.last4,k.created_at,k.last_used_at,k.future,k.permissions,g.group_id
 FROM mcp_keys k LEFT JOIN mcp_key_groups g ON g.key_id=k.id `+where+` ORDER BY k.id,g.group_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []Key{}
	for rows.Next() {
		var k Key
		var raw string
		var group *string
		if err := rows.Scan(&k.ID, &k.Name, &k.Last4, &k.CreatedAt, &k.LastUsedAt, &k.Scope.Future, &raw, &group); err != nil {
			return nil, err
		}
		if len(keys) == 0 || keys[len(keys)-1].ID != k.ID {
			if err := json.Unmarshal([]byte(raw), &k.Permissions); err != nil {
				return nil, err
			}
			k.Scope.GroupIDs = []string{}
			keys = append(keys, k)
		}
		if group != nil {
			key := &keys[len(keys)-1]
			key.Scope.GroupIDs = append(key.Scope.GroupIDs, *group)
		}
	}
	return keys, rows.Err()
}
func findKey(ctx context.Context, tx *sql.Tx, id string) (Key, error) {
	keys, err := readKeys(ctx, tx, "WHERE k.id=?", id)
	if err != nil {
		return Key{}, err
	}
	if len(keys) == 0 {
		return Key{}, errKeyMissing
	}
	return keys[0], nil
}

func ListKeys(ctx context.Context, db *store.Store) (keys []Key, err error) {
	err = db.Read(ctx, func(tx *sql.Tx) error {
		var readErr error
		keys, readErr = readKeys(ctx, tx, "")
		return readErr
	})
	return
}
func KeySummary(ctx context.Context, db *store.Store) (count int, last *string, err error) {
	err = db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT count(*),
			(SELECT last_used_at FROM mcp_keys WHERE last_used_at IS NOT NULL
			 ORDER BY rtrim(last_used_at,'Z') DESC LIMIT 1) FROM mcp_keys`).Scan(&count, &last)
	})
	return
}

func normalize(p Permissions) (Permissions, error) {
	for category, grants := range p {
		list, ok := actions[category]
		if !ok {
			return nil, invalid("permissions")
		}
		for action := range grants {
			if !slices.Contains(list, action) {
				return nil, invalid("permissions")
			}
		}
	}
	enabled := false
	out := make(Permissions)
	for category, list := range actions {
		out[category] = make(map[string]bool)
		for _, action := range list {
			grant := p[category][action]
			out[category][action] = grant
			enabled = enabled || grant
		}
	}
	if !enabled {
		return nil, invalid("permissions")
	}
	return out, nil
}

func SaveKey(ctx context.Context, db *store.Store, id string, input KeyInput) (out Issued, err error) {
	err = db.Write(ctx, func(tx *sql.Tx) error {
		k := Key{}
		if id != "" {
			found, err := findKey(ctx, tx, id)
			if err != nil {
				return err
			}
			k = found
		}
		if input.Name != nil {
			k.Name = strings.TrimSpace(*input.Name)
		}
		if k.Name == "" {
			return invalid("name")
		}
		if input.Scope != nil {
			k.Scope = *input.Scope
		}
		if !k.Scope.Future && len(k.Scope.GroupIDs) == 0 && (id == "" || input.Scope != nil) {
			return invalid("scope")
		}
		if input.Permissions != nil {
			k.Permissions = *input.Permissions
		}
		perms, err := normalize(k.Permissions)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(perms)
		if err != nil {
			return err
		}
		if id == "" {
			k.ID = "k_" + strings.ToLower(ulid.Make().String())
			out.Secret = "prism_" + randomToken()
			_, err = tx.ExecContext(ctx, `INSERT INTO mcp_keys(id,name,secret_hash,last4,created_at,future,permissions) VALUES(?,?,?,?,?,?,?)`, k.ID, k.Name, digest(out.Secret), out.Secret[len(out.Secret)-4:], time.Now().UTC().Format(time.RFC3339Nano), k.Scope.Future, string(raw))
		} else {
			_, err = tx.ExecContext(ctx, "UPDATE mcp_keys SET name=?,future=?,permissions=? WHERE id=?", k.Name, k.Scope.Future, string(raw), k.ID)
		}
		if err != nil {
			return err
		}
		if input.Scope != nil {
			if _, err := tx.ExecContext(ctx, "DELETE FROM mcp_key_groups WHERE key_id=?", k.ID); err != nil {
				return err
			}
			seen := make(map[string]bool)
			for _, group := range k.Scope.GroupIDs {
				if seen[group] {
					continue
				}
				seen[group] = true
				res, err := tx.ExecContext(ctx, "INSERT INTO mcp_key_groups(key_id,group_id) SELECT ?,id FROM groups WHERE id=?", k.ID, group)
				if err != nil {
					return err
				}
				n, err := res.RowsAffected()
				if err != nil {
					return err
				}
				if n != 1 {
					return invalid("scope.groupIds")
				}
			}
		}
		out.Key, err = findKey(ctx, tx, k.ID)
		return err
	})
	if err != nil {
		return Issued{}, err
	}
	return
}
func DeleteKey(ctx context.Context, db *store.Store, id string) error {
	return db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM mcp_keys WHERE id=?", id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return errKeyMissing
		}
		return err
	})
}
func Regenerate(ctx context.Context, db *store.Store, id string) (out Issued, err error) {
	out.Secret = "prism_" + randomToken()
	err = db.Write(ctx, func(tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, "UPDATE mcp_keys SET secret_hash=?,last4=? WHERE id=?", digest(out.Secret), out.Secret[len(out.Secret)-4:], id)
		if e != nil {
			return e
		}
		out.Key, e = findKey(ctx, tx, id)
		return e
	})
	if err != nil {
		return Issued{}, err
	}
	return
}

// Authenticate reads the current grant on each MCP request. Only the first
// successful use in a minute enters a write transaction, guarded against races.
func Authenticate(ctx context.Context, db *store.Store, secret string) (key Key, err error) {
	if !strings.HasPrefix(secret, "prism_") || len(secret) != 49 {
		return Key{}, ErrUnauthorized
	}
	hash := digest(secret)
	err = db.Read(ctx, func(tx *sql.Tx) error {
		keys, e := readKeys(ctx, tx, "WHERE k.secret_hash=?", hash)
		if e != nil {
			return e
		}
		if len(keys) == 0 {
			return ErrUnauthorized
		}
		key = keys[0]
		return nil
	})
	if err != nil {
		return Key{}, err
	}
	now := time.Now().UTC()
	if key.LastUsedAt != nil {
		last, err := time.Parse(time.RFC3339Nano, *key.LastUsedAt)
		if err != nil {
			return Key{}, err
		}
		if now.Sub(last) < time.Minute {
			return key, nil
		}
	}
	err = db.Write(ctx, func(tx *sql.Tx) error {
		// A grant may have changed while waiting for the writer.
		keys, err := readKeys(ctx, tx, "WHERE k.secret_hash=?", hash)
		if err != nil {
			return err
		}
		if len(keys) == 0 {
			return ErrUnauthorized
		}
		key = keys[0]
		if key.LastUsedAt != nil {
			last, err := time.Parse(time.RFC3339Nano, *key.LastUsedAt)
			if err != nil {
				return err
			}
			if now.Sub(last) < time.Minute {
				return nil
			}
		}
		stamp := now.Format(time.RFC3339Nano)
		_, err = tx.ExecContext(ctx, "UPDATE mcp_keys SET last_used_at=? WHERE id=?", stamp, key.ID)
		if err == nil {
			key.UsageUpdated = true
			key.LastUsedAt = &stamp
		}
		return err
	})
	return key, err
}
