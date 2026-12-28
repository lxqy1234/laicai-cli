package desktop

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"runtime"
	"strings"
	"unicode"

	"github.com/lxqy1234/laicai-cli/internal/version"
)

const (
	deviceAuditVersion    = "v2"
	extendedDeviceNotice  = "v2.1"
	maxDeviceHeaderLength = 512
)

// This is a self-reported audit signal, not a hardware proof. Use only one
// active interface, never the full list, IPs, user name or machine serial.
type deviceReport struct {
	Name        string `json:"name"`
	MAC         string `json:"mac"`
	OS          string `json:"os"`
	Instance    string `json:"instance,omitempty"`
	Arch        string `json:"arch,omitempty"`
	Environment string `json:"environment,omitempty"`
	Version     string `json:"version,omitempty"`
}

func systemDevice(notice string) deviceReport {
	name, _ := os.Hostname()
	interfaces, _ := net.Interfaces()
	report := describeDevice(name, runtime.GOOS, interfaces)
	if notice == extendedDeviceNotice {
		report.Instance = installationInstance()
		report.Arch = runtime.GOARCH
		report.Environment = runtimeEnvironment()
		report.Version = version.CLI
	}
	return report
}

func describeDevice(name, platform string, interfaces []net.Interface) deviceReport {
	name = strings.TrimSpace(name)
	// Some OS hostnames are fully-qualified. Don't send a corporate DNS suffix.
	name, _, _ = strings.Cut(name, ".")
	name = strings.TrimSpace(name)
	if len([]rune(name)) > 64 || strings.IndexFunc(name, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsNumber(r) || strings.ContainsRune("-_ ()", r))
	}) >= 0 {
		name = ""
	}
	report := deviceReport{Name: name, OS: platform}
	// A stable tie-breaker avoids reporting a different card just because the
	// OS enumerated its interfaces in a different order.
	chosen := -1
	for _, iface := range interfaces {
		hw := iface.HardwareAddr
		if iface.Flags&net.FlagUp == 0 || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 ||
			len(hw) != 6 || hw[0]&1 != 0 || (hw[0]|hw[1]|hw[2]|hw[3]|hw[4]|hw[5]) == 0 {
			continue
		}
		id := strings.ToLower(iface.Name)
		if strings.HasPrefix(id, "awdl") || strings.HasPrefix(id, "llw") ||
			strings.HasPrefix(id, "bridge") || strings.HasPrefix(id, "veth") ||
			strings.HasPrefix(id, "vethernet") || strings.HasPrefix(id, "docker") {
			continue
		}
		if chosen == -1 || iface.Index < chosen {
			report.MAC, chosen = hw.String(), iface.Index
		}
	}
	return report
}

// An optional, grant-specific key is delivered inside the signed login envelope.
// Old grants or invalid encodings must not trigger even local collection.
func (c *credential) auditKey() []byte {
	if (c.DeviceAudit != deviceAuditVersion && c.DeviceAudit != extendedDeviceNotice) ||
		len(c.DeviceKey) != base64.RawURLEncoding.EncodedLen(32) {
		return nil
	}
	key, err := base64.RawURLEncoding.Strict().DecodeString(c.DeviceKey)
	if err != nil || len(key) != 32 {
		return nil
	}
	return key
}

func (g gateway) deviceHeader(key []byte, operation, notice string) string {
	block, err := aes.NewCipher(key)
	if err != nil {
		return ""
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return ""
	}
	report := g.device(notice)
	if notice == deviceAuditVersion {
		// An update is not new consent. A v2 grant stays on its original fields.
		report = deviceReport{Name: report.Name, MAC: report.MAC, OS: report.OS}
	} else if notice == extendedDeviceNotice {
		// Even a 64-rune label can be 256 bytes. Keep room for all fields
		// and the longest 2.x version; never split a character or vary the
		// label as the CLI updates.
		const nameBytes = 180
		if len(report.Name) > nameBytes {
			report.Name = strings.TrimSpace(strings.ToValidUTF8(report.Name[:nameBytes], ""))
		}
	}
	raw, err := json.Marshal(report)
	if err != nil || len(notice)+1+base64.RawURLEncoding.EncodedLen(len(raw)+aead.Overhead()) > maxDeviceHeaderLength {
		return ""
	}
	// The gateway terminates TLS. Seal the report for BI before sending it;
	// bind it to the operation, not to the query string or deployment prefix.
	aad := []byte("laicai-cli/device/" + notice + "/" + operation)
	sealed := aead.Seal(nil, nil, raw, aad)
	return notice + "." + base64.RawURLEncoding.EncodeToString(sealed)
}
