package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testKey = "test-key"

func hashOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// publish writes a release into folder: the program and its manifest, signed with key. change may alter the manifest
// after it has been signed.
func publish(t *testing.T, folder, version, program, key string, change ...func(map[string]any)) {
	t.Helper()
	manifest := map[string]any{"latest_version": version, "sha256": hashOf(program), "package_url": "maillens.exe",
		"size": len(program), "hmac": Sign(key, version, hashOf(program), int64(len(program)))}
	for _, c := range change {
		c(manifest)
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(folder, "maillens.exe"), program)
	put(t, filepath.Join(folder, ManifestName), "\xef\xbb\xbf"+string(data))
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

func content(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The signature of the release script (and of the other programs whose releases are signed with the same key).
func TestTheSignatureIsTheOneOfTheReleaseScript(t *testing.T) {
	// hmac.new(b"test-key", f"0.2.2|{hashlib.sha256(b'program').hexdigest()}|7".encode(), hashlib.sha256).hexdigest()
	const python = "cc8e2cf9c42448b93246864a64a61cb36b9aec2b4bae658fc8ea66a91895c24f"
	if got := Sign(testKey, "0.2.2", hashOf("program"), 7); got != python {
		t.Fatalf("Sign = %s, want %s", got, python)
	}
}

func TestASignedReleaseIsReadFromTheReleaseFolder(t *testing.T) {
	static := t.TempDir()
	publish(t, static, "v0.2.2", "program", testKey, func(m map[string]any) {
		m["hmac"] = strings.ToUpper(Sign(testKey, "0.2.2", hashOf("program"), 7)) // the version is signed without the v
	})
	release := NewRelease(static, testKey)
	m, err := release.Manifest(context.Background())
	if err != nil || m.LatestVersion != "0.2.2" || m.Size != 7 || release.Address() != filepath.Join(static, "maillens.json") {
		t.Fatalf("%+v %v at %s", m, err, release.Address())
	}
	program, size, err := release.Open(context.Background(), m)
	if err != nil || size != 7 {
		t.Fatalf("open: %d %v", size, err)
	}
	defer program.Close()
	if data, _ := io.ReadAll(program); string(data) != "program" {
		t.Fatalf("program = %q", data)
	}
}

func TestAReleaseThatIsNotSignedWithTheKeyIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		key    string
		change func(map[string]any)
	}{
		"another key":         {testKey, func(m map[string]any) { m["hmac"] = Sign("other", "0.2.2", hashOf("program"), 7) }},
		"no signature":        {testKey, func(m map[string]any) { delete(m, "hmac") }},
		"another version":     {testKey, func(m map[string]any) { m["latest_version"] = "0.2.3" }},
		"another program":     {testKey, func(m map[string]any) { m["sha256"] = hashOf("other") }},
		"another size":        {testKey, func(m map[string]any) { m["size"] = 8 }},
		"no key on this side": {"", func(m map[string]any) { m["hmac"] = Sign("", "0.2.2", hashOf("program"), 7) }},
	} {
		static := t.TempDir()
		publish(t, static, "0.2.2", "program", testKey, tc.change)
		if _, err := NewRelease(static, tc.key).Manifest(context.Background()); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

func TestTheProgramHasToLieNextToItsManifest(t *testing.T) {
	for _, address := range []string{"../maillens.exe", `..\maillens.exe`, `\\other\share\maillens.exe`, "C:maillens.exe", "http://other/maillens.exe", "..", "."} {
		static := t.TempDir()
		publish(t, static, "0.2.2", "program", testKey, func(m map[string]any) { m["package_url"] = address })
		if _, err := NewRelease(static, testKey).Manifest(context.Background()); err == nil || !strings.Contains(err.Error(), "package_url") {
			t.Errorf("%s: error = %v", address, err)
		}
	}
}

func TestAManifestThatIsNotThereOrTooLong(t *testing.T) {
	static := t.TempDir()
	if _, err := NewRelease(static, testKey).Manifest(context.Background()); err == nil || !strings.Contains(err.Error(), "read the manifest") {
		t.Errorf("missing: %v", err)
	}
	put(t, filepath.Join(static, ManifestName), strings.Repeat(" ", 70<<10))
	if _, err := NewRelease(static, testKey).Manifest(context.Background()); err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Errorf("too long: %v", err)
	}
}
