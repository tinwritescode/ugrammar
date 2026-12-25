package minisign

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testdata holds throwaway keys and a signature of "hello update" made by the Tauri CLI, which signed every
// release before this package did.
func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func publicKey(t *testing.T, name string) PublicKey {
	t.Helper()
	k, err := ParsePublicKey(read(t, name))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestVerifiesTheTauriSignature(t *testing.T) {
	k, sig := publicKey(t, "throwaway.pub"), read(t, "data.sig")
	if err := k.Verify([]byte("hello update"), sig); err != nil {
		t.Fatal(err)
	}
	if k.Verify([]byte("hello updatE"), sig) == nil {
		t.Error("accepted changed data")
	}
	if publicKey(t, "password.pub").Verify([]byte("hello update"), sig) == nil {
		t.Error("accepted another key")
	}
}

func TestOpensTauriSecretKeysAndSigns(t *testing.T) {
	for _, c := range []struct{ name, password string }{{"throwaway", ""}, {"password", "pw"}} {
		secret, err := ParseSecretKey(read(t, c.name+".key"), c.password)
		if err != nil {
			t.Fatal(c.name, err)
		}
		pub := publicKey(t, c.name+".pub")
		if secret.Public().String() != pub.String() {
			t.Error(c.name, "opened to another key")
		}
		if err := pub.Verify([]byte("x"), secret.Sign([]byte("x"), "timestamp:1\tfile:x")); err != nil {
			t.Error(c.name, err)
		}
	}
	if _, err := ParseSecretKey(read(t, "password.key"), "no"); err == nil {
		t.Error("accepted a wrong password")
	}
}

func TestRejectsAChangedComment(t *testing.T) {
	k := Generate()
	sig := k.Sign([]byte("x"), "version:1.0.0")
	file, _ := b64.DecodeString(sig)
	changed := b64.EncodeToString([]byte(strings.Replace(string(file), "version:1.0.0", "version:9.0.0", 1)))
	if k.Public().Verify([]byte("x"), changed) == nil {
		t.Error("accepted a changed comment")
	}
}

func TestMalformedInputIsAnError(t *testing.T) {
	k := Generate().Public()
	for _, s := range []string{"", "!!", b64.EncodeToString([]byte("a\nb\nc\nd")), b64.EncodeToString([]byte("a\nAAAA\ntrusted comment: x\nAAAA"))} {
		if k.Verify(nil, s) == nil {
			t.Errorf("signature %q accepted", s)
		}
		if _, err := ParsePublicKey(s); err == nil {
			t.Errorf("public key %q accepted", s)
		}
		if _, err := ParseSecretKey(s, ""); err == nil {
			t.Errorf("secret key %q accepted", s)
		}
	}
}
