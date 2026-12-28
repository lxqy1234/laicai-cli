package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/zalando/go-keyring"
	ss "github.com/zalando/go-keyring/secret_service"
)

const (
	secretService = "org.freedesktop.secrets"
	secretAPI     = "org.freedesktop.Secret."
	secretTimeout = 5 * time.Second
)

var noService = errors.New("no Secret Service")

func platformBackend(namespace string) (vaultBackend, error) {
	open := func() (vaultItems, error) { return openSecrets(namespace, secretTimeout) }
	desktop, err := open()
	if err == nil {
		desktop.close()
	} else if !errors.Is(err, noService) {
		// A locked, stalled, misconfigured or inaccessible service is not an
		// invitation to bypass the user's normal credential store.
		return vaultBackend{}, vaultError(err)
	}

	// Finish a short session in its original store if the desktop becomes
	// available while it is live. Never promote a temporary grant to disk.
	memory, keyErr := kernelSession(namespace)
	if keyErr != nil {
		if err == nil {
			return vaultBackend{}, sessionUnreadable
		}
		return vaultBackend{}, sessionUnavailable
	}
	worker := processStore(memory)
	_, workerErr := worker.inspect()
	if workerErr == nil {
		// Finding a socket and then losing the peer is not the same as
		// having no socket before the command began.
		if _, e := worker.call(sessionRequest{Op: "status"}); e != nil {
			workerErr = sessionUnreadable
		}
	}
	active, keyErr := memory.active()
	choice, err := selectLinuxStorage(err == nil, workerErr, active, keyErr)
	if err != nil {
		return vaultBackend{}, err
	}
	switch choice {
	case secretServiceStore:
		return vaultBackend{open: open}, nil
	case processMemoryStore:
		return worker.backend()
	case kernelStore:
		return vaultBackend{
			open:      func() (vaultItems, error) { return memory, nil },
			temporary: true, byteLimit: sessionItemLimit,
		}, nil
	default:
		return vaultBackend{}, sessionUnreadable
	}
}

func platformVaultError(err error) error {
	if errors.Is(err, noKernel) {
		return sessionUnavailable
	}
	if errors.Is(err, noService) {
		return keyringMissing
	}
	var e dbus.Error
	if errors.As(err, &e) {
		switch e.Name {
		case "org.freedesktop.Secret.Error.IsLocked", "org.freedesktop.DBus.Error.AccessDenied":
			return keyringLocked
		case "org.freedesktop.DBus.Error.UnknownObject":
			return keyringMissing
		case "org.freedesktop.DBus.Error.Timeout", "org.freedesktop.DBus.Error.NoReply":
			return keyringTimeout
		}
	}
	return storageError
}

// The default go-keyring Linux provider starts dbus-launch when no bus exists
// and waits indefinitely for an Unlock prompt. Keep its collection, labels,
// attributes and secret format, but open only an existing local user bus and
// honor an absolute deadline for the entire two-slot operation.
func sessionSocket(address string) (string, error) {
	if address == "" || address == "autolaunch:" {
		return fmt.Sprintf("/run/user/%d/bus", os.Geteuid()), nil
	}
	opts, ok := strings.CutPrefix(address, "unix:")
	if !ok || strings.Contains(opts, ";") {
		return "", storageError
	}
	var path string
	for _, entry := range strings.Split(opts, ",") {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			return "", storageError
		}
		if k == "guid" {
			continue
		}
		value, err := dbus.UnescapeBusAddressValue(v)
		if err != nil || path != "" || value == "" || strings.ContainsRune(value, 0) {
			return "", storageError
		}
		switch {
		case k == "path" && filepath.IsAbs(value):
			path = value
		case k == "abstract":
			path = "@" + value
		default:
			return "", storageError
		}
	}
	if path == "" {
		return "", storageError
	}
	return path, nil
}

func userBus(ctx context.Context) (*dbus.Conn, error) {
	path, err := sessionSocket(os.Getenv("DBUS_SESSION_BUS_ADDRESS"))
	if err != nil {
		return nil, err
	}
	// Some containers forbid even creating an AF_UNIX socket. Distinguish
	// an absent bus from denied access to one that actually exists.
	if filepath.IsAbs(path) {
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, noService
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSocket == 0 {
			return nil, storageError
		}
	}
	sock, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, noService
	}
	if err != nil {
		return nil, err
	}
	c := sock.(*net.UnixConn)
	if !sameUser(c) {
		c.Close()
		return nil, keyringLocked
	}
	if deadline, ok := ctx.Deadline(); !ok || c.SetDeadline(deadline) != nil {
		c.Close()
		return nil, storageError
	}
	conn, err := dbus.ConnectUnix(c, dbus.WithContext(ctx))
	if err != nil {
		c.Close()
	}
	return conn, err
}

type secretItems struct {
	namespace        string
	ctx              context.Context
	cancel           context.CancelFunc
	bus              *dbus.Conn
	root, collection dbus.BusObject
	session          dbus.ObjectPath
}

func openSecrets(namespace string, timeout time.Duration) (*secretItems, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	bus, err := userBus(ctx)
	if err != nil {
		defer cancel()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	s := &secretItems{
		namespace: namespace, ctx: ctx, cancel: cancel, bus: bus,
		root: bus.Object(secretService, "/org/freedesktop/secrets"),
	}
	if err := s.selectCollection(); err != nil {
		defer s.close()
		return nil, s.failure(err)
	}
	return s, nil
}

func (s *secretItems) close() {
	defer s.cancel()
	defer s.bus.Close()
	if s.session != "" {
		s.bus.Object(secretService, s.session).CallWithContext(s.ctx, secretAPI+"Session.Close", 0)
	}
}

func (s *secretItems) failure(err error) error {
	if err != nil && s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	return err
}

func (s *secretItems) selectCollection() error {
	collections, err := s.root.GetProperty(secretAPI + "Service.Collections")
	if err != nil {
		var e dbus.Error
		if errors.As(err, &e) && e.Name == "org.freedesktop.DBus.Error.ServiceUnknown" {
			return noService
		}
		return err
	}
	paths, ok := collections.Value().([]dbus.ObjectPath)
	if !ok {
		return storageError
	}
	path := dbus.ObjectPath("/org/freedesktop/secrets/aliases/default")
	for _, p := range paths {
		if p == "/org/freedesktop/secrets/collection/login" {
			path = p
			break
		}
	}
	s.collection = s.bus.Object(secretService, path)
	return checkUnlocked(s.collection, "Collection")
}

func checkUnlocked(obj dbus.BusObject, kind string) error {
	result, err := obj.GetProperty(secretAPI + kind + ".Locked")
	if err != nil {
		return err
	}
	if result.Value() != false {
		return keyringLocked
	}
	return nil
}

func (s *secretItems) openSession() error {
	if s.session != "" {
		return nil
	}
	var output dbus.Variant
	err := s.root.CallWithContext(s.ctx, secretAPI+"Service.OpenSession", 0, "plain", dbus.MakeVariant("")).Store(&output, &s.session)
	if err != nil {
		return s.failure(err)
	}
	if !s.session.IsValid() || s.session == "/" {
		return storageError
	}
	return nil
}

func (s *secretItems) attributes(slot string) map[string]string {
	return map[string]string{"service": s.namespace, "username": slot}
}

func (s *secretItems) find(slot string) (dbus.BusObject, error) {
	var paths []dbus.ObjectPath
	if err := s.collection.CallWithContext(s.ctx, secretAPI+"Collection.SearchItems", 0, s.attributes(slot)).Store(&paths); err != nil {
		return nil, s.failure(err)
	}
	if len(paths) == 0 {
		return nil, keyring.ErrNotFound
	}
	if len(paths) != 1 {
		return nil, storageError
	}
	item := s.bus.Object(secretService, paths[0])
	return item, s.failure(checkUnlocked(item, "Item"))
}

func (s *secretItems) get(slot string) (string, error) {
	item, err := s.find(slot)
	if err != nil {
		return "", err
	}
	if err := s.openSession(); err != nil {
		return "", err
	}
	var secret ss.Secret
	if err := item.CallWithContext(s.ctx, secretAPI+"Item.GetSecret", 0, s.session).Store(&secret); err != nil {
		return "", s.failure(err)
	}
	if secret.Session != s.session || len(secret.Parameters) != 0 {
		return "", storageError
	}
	return string(secret.Value), nil
}

func (s *secretItems) set(slot, raw string, _ time.Time) error {
	if err := s.openSession(); err != nil {
		return err
	}
	properties := map[string]dbus.Variant{
		secretAPI + "Item.Label":      dbus.MakeVariant(fmt.Sprintf("Password for '%s' on '%s'", slot, s.namespace)),
		secretAPI + "Item.Attributes": dbus.MakeVariant(s.attributes(slot)),
	}
	var item, prompt dbus.ObjectPath
	if err := s.collection.CallWithContext(s.ctx, secretAPI+"Collection.CreateItem", 0, properties, ss.NewSecret(s.session, raw), true).Store(&item, &prompt); err != nil {
		return s.failure(err)
	}
	if prompt != "/" {
		return keyringLocked
	}
	return nil
}

func (s *secretItems) remove(slot string) error {
	obj, err := s.find(slot)
	if err != nil {
		return err
	}
	var prompt dbus.ObjectPath
	if err := obj.CallWithContext(s.ctx, secretAPI+"Item.Delete", 0).Store(&prompt); err != nil {
		return s.failure(err)
	}
	if prompt != "/" {
		return keyringLocked
	}
	return nil
}
