package desktop

import (
	"crypto/rand"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/lxqy1234/laicai-cli/internal/host"
)

const (
	instanceBytes = 16
	instanceMark  = "laicai-instance-v1:"
)

// This is a random label for this installation, not a credential, account
// number or host fingerprint. Only the extended device notice enables it.
// Installing a newer executable keeps it; rebuilding the installation does not.
func installationInstance() string {
	base, err := host.InstallBase()
	if err != nil || !instanceDirectory(base) {
		return ""
	}
	path := filepath.Join(base, "instance-"+environment+".id")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		if err := createInstance(path); err != nil && !os.IsExist(err) {
			return ""
		}
		info, err = os.Lstat(path)
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(instanceMark)+instanceBytes) ||
		(runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return ""
	}
	f, err := os.OpenInRoot(base, filepath.Base(path))
	if err != nil {
		return ""
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return ""
	}
	// Never reinterpret unrelated file contents as a device label.
	var mark [len(instanceMark)]byte
	if _, err := io.ReadFull(f, mark[:]); err != nil || string(mark[:]) != instanceMark {
		return ""
	}
	var id [instanceBytes]byte
	if _, err := io.ReadFull(f, id[:]); err != nil || id == [instanceBytes]byte{} {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(id[:])
}

// The runtime may create its own installation directory, never a missing
// user profile. Check the user-controlled parents before writing through them.
func instanceDirectory(base string) bool {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return false
	}
	for dir := filepath.Dir(base); ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return false
		}
		if dir == filepath.Clean(home) || dir == filepath.Dir(dir) {
			break
		}
	}
	info, err := os.Lstat(base)
	if os.IsNotExist(err) {
		if err := os.Mkdir(base, 0700); err != nil && !os.IsExist(err) {
			return false
		}
		info, err = os.Lstat(base)
	}
	return err == nil && info.IsDir() && (runtime.GOOS == "windows" || info.Mode().Perm()&0022 == 0)
}

// Publish a complete file without clobbering a concurrent installer's ID
// or following an existing link. Unsupported/read-only volumes omit the ID;
// a failed audit signal must never block sign-out.
func createInstance(path string) error {
	var id [instanceBytes]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".instance-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append([]byte(instanceMark), id[:]...))
	if closeErr := f.Close(); closeErr != nil {
		return closeErr
	}
	if err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}
