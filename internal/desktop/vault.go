package desktop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/gofrs/flock"
	"github.com/zalando/go-keyring"
)

const (
	current = "current"
	pending = "pending"
)

type credential struct {
	GrantID    string    `json:"grantId"`
	Account    string    `json:"account"`
	ExpiresAt  time.Time `json:"expiresAt"`
	Gateway    string    `json:"gatewayKey,omitempty"`
	Token      string    `json:"token"`
	Activation string    `json:"activation,omitempty"`
	Verified   time.Time `json:"verifiedAt"`
}

var (
	validID      = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$`)
	validToken   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	validProof   = regexp.MustCompile(`^[a-zA-Z0-9_-]{43}$`)
	validGateway = regexp.MustCompile(`^[!-~]{16,}$`)
)

func (c *credential) valid(slot string) bool {
	return validID.MatchString(c.GrantID) && !c.ExpiresAt.IsZero() && c.Account != "" &&
		len(c.Gateway) <= 1024 && validGateway.MatchString(c.Gateway) && validToken.MatchString(c.Token) &&
		((slot == current && c.Activation == "") || (slot == pending && validProof.MatchString(c.Activation)))
}

type vault interface {
	load(slot string) (*credential, error)
	save(slot string, c *credential) error
	remove(slot string) error
}

type systemVault struct{}

// Keep the application-wide gateway key separate from the personal token.
// GrantID binds the two items; an interrupted write cannot mix two accounts.
type gatewayItem struct {
	GrantID string `json:"grantId"`
	Key     string `json:"key"`
}

func (systemVault) load(slot string) (*credential, error) {
	raw, err := keyring.Get(service, slot)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil, nil
	}
	var value credential
	if err != nil || json.Unmarshal([]byte(raw), &value) != nil || value.Gateway != "" {
		return nil, storageError
	}
	rawKey, err := keyring.Get(service, slot+".gateway")
	var item gatewayItem
	if err != nil || json.Unmarshal([]byte(rawKey), &item) != nil || item.GrantID != value.GrantID {
		return nil, storageError
	}
	value.Gateway = item.Key
	if !value.valid(slot) {
		return nil, storageError
	}
	return &value, nil
}

func (systemVault) save(slot string, c *credential) error {
	if !c.valid(slot) {
		return storageError
	}
	// Write the gateway first: until the personal item is committed, a new
	// pending slot is invisible. Keep pending throughout promotion to current.
	if err := storeItem(slot+".gateway", gatewayItem{c.GrantID, c.Gateway}); err != nil {
		return err
	}
	personal := *c
	personal.Gateway = ""
	return storeItem(slot, personal)
}

func storeItem(slot string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil || keyring.Set(service, slot, string(raw)) != nil {
		return storageError
	}
	// A successful write alone is not enough before invalidating an older grant.
	recovered, err := keyring.Get(service, slot)
	if err != nil || recovered != string(raw) {
		return storageError
	}
	return nil
}

func (systemVault) remove(slot string) error {
	for _, name := range []string{slot, slot + ".gateway"} {
		if err := keyring.Delete(service, name); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			return storageError
		}
	}
	return nil
}

// This empty, per-environment OS lock contains no login metadata or credentials.
func lockSession() (func(), error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, storageError
	}
	dir := filepath.Join(cache, "laicai-cli")
	if os.MkdirAll(dir, 0700) != nil {
		return nil, storageError
	}
	lock := flock.New(filepath.Join(dir, environment+".lock"))
	acquired, err := lock.TryLock()
	if err != nil {
		return nil, storageError
	}
	if !acquired {
		return nil, &Problem{3, "AUTH_BUSY", "另一条登录或退出命令正在执行，请先完成它。"}
	}
	return func() { _ = lock.Unlock() }, nil
}
