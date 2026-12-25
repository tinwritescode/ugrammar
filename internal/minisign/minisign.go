// Package minisign signs and verifies update archives in the minisign format, with the key and signature
// files of the app's earlier releases, so installed copies keep updating. Keys and signatures travel as the
// base64 of the whole minisign file.
package minisign

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"strings"

	"golang.org/x/crypto/blake2b"
	"golang.org/x/crypto/scrypt"
)

const (
	commentPrefix = "untrusted comment: "
	trustedPrefix = "trusted comment: "
	keyIDLen      = 8
)

var b64 = base64.StdEncoding

type PublicKey struct {
	id  [keyIDLen]byte
	key ed25519.PublicKey
}

type SecretKey struct {
	id  [keyIDLen]byte
	key ed25519.PrivateKey
}

// unwrap decodes the outer base64 and returns the file's lines.
func unwrap(s string) ([]string, error) {
	b, err := b64.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines, nil
}

func ParsePublicKey(s string) (PublicKey, error) {
	var k PublicKey
	lines, err := unwrap(s)
	if err != nil || len(lines) < 2 {
		return k, errors.New("minisign: malformed public key")
	}
	b, err := b64.DecodeString(lines[1])
	if err != nil || len(b) != 2+keyIDLen+ed25519.PublicKeySize || string(b[:2]) != "Ed" {
		return k, errors.New("minisign: malformed public key")
	}
	copy(k.id[:], b[2:])
	k.key = ed25519.PublicKey(b[2+keyIDLen:])
	return k, nil
}

// Verify checks a signature over data, and the signed ("trusted") comment in it.
func (k PublicKey) Verify(data []byte, signature string) error {
	lines, err := unwrap(signature)
	if err != nil || len(lines) < 4 || !strings.HasPrefix(lines[2], trustedPrefix) {
		return errors.New("minisign: malformed signature")
	}
	sig, err1 := b64.DecodeString(lines[1])
	global, err2 := b64.DecodeString(lines[3])
	if err1 != nil || err2 != nil || len(sig) != 2+keyIDLen+ed25519.SignatureSize || len(global) != ed25519.SignatureSize {
		return errors.New("minisign: malformed signature")
	}
	// "ED" signs a BLAKE2b hash of the data. The older "Ed" was never used for this app.
	if string(sig[:2]) != "ED" {
		return errors.New("minisign: unsupported algorithm")
	}
	if !bytes.Equal(sig[2:2+keyIDLen], k.id[:]) {
		return errors.New("minisign: signed with another key")
	}
	raw := sig[2+keyIDLen:]
	hash := blake2b.Sum512(data)
	if !ed25519.Verify(k.key, hash[:], raw) {
		return errors.New("minisign: wrong signature")
	}
	if !ed25519.Verify(k.key, append(bytes.Clone(raw), strings.TrimPrefix(lines[2], trustedPrefix)...), global) {
		return errors.New("minisign: wrong comment signature")
	}
	return nil
}

// ParseSecretKey opens an encrypted secret key file.
func ParseSecretKey(s, password string) (SecretKey, error) {
	var k SecretKey
	malformed := errors.New("minisign: malformed secret key")
	lines, err := unwrap(s)
	if err != nil || len(lines) < 2 {
		return k, malformed
	}
	b, err := b64.DecodeString(lines[1])
	// Algorithm, key derivation, checksum algorithm, salt, two scrypt limits, then id + key + checksum encrypted.
	const saltAt, limitsAt, secretAt, secretLen = 6, 38, 54, keyIDLen + ed25519.PrivateKeySize + 32
	if err != nil || len(b) != secretAt+secretLen || string(b[:6]) != "EdScB2" {
		return k, malformed
	}
	n, r, p := scryptParams(binary.LittleEndian.Uint64(b[limitsAt:]), binary.LittleEndian.Uint64(b[limitsAt+8:]))
	stream, err := scrypt.Key([]byte(password), b[saltAt:limitsAt], n, r, p, secretLen)
	if err != nil {
		return k, err
	}
	secret := b[secretAt:]
	for i := range secret {
		secret[i] ^= stream[i]
	}
	id, key, sum := secret[:keyIDLen], secret[keyIDLen:keyIDLen+ed25519.PrivateKeySize], secret[keyIDLen+ed25519.PrivateKeySize:]
	if want := blake2b.Sum256(append(append([]byte("Ed"), id...), key...)); !bytes.Equal(sum, want[:]) {
		return k, errors.New("minisign: wrong password")
	}
	copy(k.id[:], id)
	k.key = ed25519.PrivateKey(key)
	return k, nil
}

// scryptParams is libsodium's pickparams: the format stores limits, not N, r and p.
func scryptParams(ops, mem uint64) (n, r, p int) {
	ops = max(ops, 32768)
	r = 8
	if ops < mem/32 {
		return 1 << log2(ops/uint64(r*4)), r, 1
	}
	logN := log2(mem / uint64(r*128))
	maxRP := min((ops/4)/(1<<logN), 0x3fffffff)
	return 1 << logN, r, int(maxRP) / r
}

// log2 is the largest power, at least 1, whose double is over v.
func log2(v uint64) int { return max(1, bits.Len64(v)-1) }

func (k SecretKey) Public() PublicKey {
	return PublicKey{k.id, k.key.Public().(ed25519.PublicKey)}
}

// Sign returns the signature file, base64-wrapped. comment is signed too, and must be one line.
func (k SecretKey) Sign(data []byte, comment string) string {
	hash := blake2b.Sum512(data)
	raw := ed25519.Sign(k.key, hash[:])
	global := ed25519.Sign(k.key, append(bytes.Clone(raw), comment...))
	line := append(append([]byte("ED"), k.id[:]...), raw...)
	return b64.EncodeToString(fmt.Appendf(nil, "%ssignature from ugrammar secret key\n%s\n%s%s\n%s\n",
		commentPrefix, b64.EncodeToString(line), trustedPrefix, comment, b64.EncodeToString(global)))
}

// Generate makes a key for tests; releases use the existing one.
func Generate() SecretKey {
	var k SecretKey
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err) // crypto/rand does not fail
	}
	_, _ = rand.Read(k.id[:])
	k.key = key
	return k
}

func (k PublicKey) String() string {
	line := append(append([]byte("Ed"), k.id[:]...), k.key...)
	return b64.EncodeToString(fmt.Appendf(nil, "%sminisign public key\n%s\n", commentPrefix, b64.EncodeToString(line)))
}
