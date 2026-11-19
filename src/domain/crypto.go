package domain

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"gopkg.in/yaml.v3"
)

var (
	ErrInvalidHexKey       = errors.New("invalid hex-encoded public key")
	ErrInvalidHexSignature = errors.New("invalid hex-encoded signature")
	ErrInvalidKeyLength    = errors.New("ed25519 public key must be exactly 32 bytes (64 hex characters)")
	ErrInvalidSigLength    = errors.New("ed25519 signature must be exactly 64 bytes (128 hex characters)")
	ErrMissingPublicKey    = errors.New("signature entry is missing a resolvable public_key or did:key")
	ErrInvalidDIDKey       = errors.New("invalid did:key multibase Ed25519 public key")
)

const base58BTCAlphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// ComputeSHA256 returns standard lowercase hex sha256 checksum.
func ComputeSHA256(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// VerifySHA256 checks if data matches expected hex hash (with optional 'sha256:' prefix).
func VerifySHA256(data []byte, expectedHash string) bool {
	cleanExpected := strings.ToLower(strings.TrimSpace(expectedHash))
	cleanExpected = strings.TrimPrefix(cleanExpected, "sha256:")
	computed := ComputeSHA256(data)
	return computed == cleanExpected
}

// VerifyEd25519Signature validates digital authorship of message against an Ed25519 hex public key and hex signature.
func VerifyEd25519Signature(publicKeyHex string, message []byte, signatureHex string) (bool, error) {
	cleanPubKey := strings.TrimSpace(publicKeyHex)
	pubBytes, err := hex.DecodeString(cleanPubKey)
	if err != nil {
		return false, ErrInvalidHexKey
	}
	if len(pubBytes) != ed25519.PublicKeySize {
		return false, ErrInvalidKeyLength
	}

	cleanSig := strings.TrimSpace(signatureHex)
	sigBytes, err := hex.DecodeString(cleanSig)
	if err != nil {
		return false, ErrInvalidHexSignature
	}
	if len(sigBytes) != ed25519.SignatureSize {
		return false, ErrInvalidSigLength
	}

	valid := ed25519.Verify(pubBytes, message, sigBytes)
	return valid, nil
}

// ParseOpenSSHEd25519PublicKey parses an OpenSSH authorized_keys line (e.g. "ssh-ed25519 AAAAC3... user@host")
// and extracts the 32-byte Ed25519 public key and its hex representation.
func ParseOpenSSHEd25519PublicKey(authorizedKeyLine string) (ed25519.PublicKey, string, error) {
	clean := strings.TrimSpace(authorizedKeyLine)
	fields := strings.Fields(clean)
	if len(fields) < 2 {
		return nil, "", errors.New("invalid openssh key format: expected 'ssh-ed25519 <base64>'")
	}
	if fields[0] != "ssh-ed25519" {
		return nil, "", fmt.Errorf("unsupported key type '%s', only 'ssh-ed25519' is supported", fields[0])
	}

	raw, err := base64.StdEncoding.DecodeString(fields[1])
	if err != nil {
		return nil, "", fmt.Errorf("failed to base64-decode openssh key: %w", err)
	}

	// Wire format: [4 bytes type len] [11 bytes "ssh-ed25519"] [4 bytes key len] [32 bytes key]
	if len(raw) < 4+11+4+ed25519.PublicKeySize {
		return nil, "", errors.New("openssh public key wire buffer is too short")
	}

	typeLen := binary.BigEndian.Uint32(raw[0:4])
	if typeLen != 11 || string(raw[4:4+typeLen]) != "ssh-ed25519" {
		return nil, "", errors.New("mismatched key type inside ssh wire format")
	}

	offset := 4 + typeLen
	keyLen := binary.BigEndian.Uint32(raw[offset : offset+4])
	if int(keyLen) != ed25519.PublicKeySize {
		return nil, "", fmt.Errorf("expected ed25519 key length %d, got %d", ed25519.PublicKeySize, keyLen)
	}

	pubKeyBytes := raw[offset+4 : offset+4+keyLen]
	pubKeyHex := hex.EncodeToString(pubKeyBytes)
	return ed25519.PublicKey(pubKeyBytes), pubKeyHex, nil
}

// ParseDIDKeyEd25519 decodes a W3C did:key:z6Mk... Ed25519 identifier (multibase base58btc + multicodec 0xed01)
// into a 32-byte Ed25519 public key and lowercase hex string.
func ParseDIDKeyEd25519(didKey string) (ed25519.PublicKey, string, error) {
	trimmed := strings.TrimSpace(didKey)
	if idx := strings.IndexByte(trimmed, '#'); idx != -1 {
		trimmed = trimmed[:idx]
	}
	if !strings.HasPrefix(trimmed, "did:key:z") {
		return nil, "", ErrInvalidDIDKey
	}
	b58 := strings.TrimPrefix(trimmed, "did:key:z")
	decoded, err := decodeBase58BTC(b58)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrInvalidDIDKey, err)
	}
	if len(decoded) != 2+ed25519.PublicKeySize || decoded[0] != 0xed || decoded[1] != 0x01 {
		return nil, "", ErrInvalidDIDKey
	}
	pub := make([]byte, ed25519.PublicKeySize)
	copy(pub, decoded[2:])
	return ed25519.PublicKey(pub), hex.EncodeToString(pub), nil
}

func decodeBase58BTC(input string) ([]byte, error) {
	if input == "" {
		return nil, errors.New("empty base58 string")
	}
	num := big.NewInt(0)
	radix := big.NewInt(58)
	for i := 0; i < len(input); i++ {
		idx := strings.IndexByte(base58BTCAlphabet, input[i])
		if idx == -1 {
			return nil, fmt.Errorf("invalid base58 character '%c'", input[i])
		}
		num.Mul(num, radix)
		num.Add(num, big.NewInt(int64(idx)))
	}
	leadingZeros := 0
	for leadingZeros < len(input) && input[leadingZeros] == '1' {
		leadingZeros++
	}
	raw := num.Bytes()
	out := make([]byte, leadingZeros+len(raw))
	copy(out[leadingZeros:], raw)
	return out, nil
}

// EncodeDIDKeyEd25519 encodes a 32-byte Ed25519 public key into a canonical W3C did:key:z6Mk... string.
func EncodeDIDKeyEd25519(pub ed25519.PublicKey) (string, error) {
	if len(pub) != ed25519.PublicKeySize {
		return "", ErrInvalidKeyLength
	}
	payload := append([]byte{0xed, 0x01}, pub...)
	num := new(big.Int).SetBytes(payload)
	radix := big.NewInt(58)
	zero := big.NewInt(0)
	mod := new(big.Int)
	var encoded []byte
	for num.Cmp(zero) > 0 {
		num.DivMod(num, radix, mod)
		encoded = append(encoded, base58BTCAlphabet[mod.Int64()])
	}
	for i, j := 0, len(encoded)-1; i < j; i, j = i+1, j-1 {
		encoded[i], encoded[j] = encoded[j], encoded[i]
	}
	return "did:key:z" + string(encoded), nil
}

// CanonicalizeJCS serializes an arbitrary YAML/JSON structure according to RFC 8785 (JSON Canonicalization Scheme):
// UTF-16 code unit key ordering, zero whitespace, unescaped '<'/'>'/'&', and canonical number formatting.
func CanonicalizeJCS(v interface{}) ([]byte, error) {
	norm := NormalizeYAMLValue(v)
	var buf bytes.Buffer
	if err := writeJCSValue(&buf, norm); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeJCSValue(buf *bytes.Buffer, v interface{}) error {
	if v == nil {
		buf.WriteString("null")
		return nil
	}
	switch val := v.(type) {
	case bool:
		if val {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
		return nil
	case string:
		return writeJCSString(buf, val)
	case int:
		buf.WriteString(strconv.Itoa(val))
		return nil
	case int64:
		buf.WriteString(strconv.FormatInt(val, 10))
		return nil
	case uint64:
		buf.WriteString(strconv.FormatUint(val, 10))
		return nil
	case float64:
		if math.IsNaN(val) || math.IsInf(val, 0) {
			return errors.New("JCS forbids NaN or Infinity numbers")
		}
		if val == 0 {
			buf.WriteString("0")
			return nil
		}
		buf.WriteString(strconv.FormatFloat(val, 'g', -1, 64))
		return nil
	case json.Number:
		f, err := val.Float64()
		if err != nil {
			buf.WriteString(val.String())
			return nil
		}
		return writeJCSValue(buf, f)
	case []interface{}:
		buf.WriteByte('[')
		for i, elem := range val {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeJCSValue(buf, elem); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
		return nil
	case map[string]interface{}:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			return compareUTF16CodeUnits(keys[i], keys[j]) < 0
		})
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeJCSString(buf, k); err != nil {
				return err
			}
			buf.WriteByte(':')
			if err := writeJCSValue(buf, val[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
		return nil
	default:
		// Marshal and re-decode custom structs cleanly
		raw, err := json.Marshal(val)
		if err != nil {
			return err
		}
		var generic interface{}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&generic); err != nil {
			return err
		}
		return writeJCSValue(buf, generic)
	}
}

func writeJCSString(buf *bytes.Buffer, s string) error {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return err
	}
	b := tmp.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	buf.Write(b)
	return nil
}

func compareUTF16CodeUnits(a, b string) int {
	ua := utf16.Encode([]rune(a))
	ub := utf16.Encode([]rune(b))
	minLen := len(ua)
	if len(ub) < minLen {
		minLen = len(ub)
	}
	for i := 0; i < minLen; i++ {
		if ua[i] < ub[i] {
			return -1
		}
		if ua[i] > ub[i] {
			return 1
		}
	}
	if len(ua) < len(ub) {
		return -1
	}
	if len(ua) > len(ub) {
		return 1
	}
	return 0
}

// ComputeConceptSigningDigest builds the canonical OKF v0.3 signing payload
// (RFC 8785 JCS of YAML frontmatter excluding "signatures", plus "\n" and raw UTF-8 Markdown body bytes)
// and returns both its 32-byte SHA-256 digest (§7, §14.2) and the pre-hash canonical payload bytes.
func ComputeConceptSigningDigest(rawContent string) ([32]byte, []byte, error) {
	var zero [32]byte
	fmText, body, ok := SplitConceptDocument(rawContent)
	if !ok {
		return zero, nil, errors.New("document lacks valid YAML frontmatter delimiters '---'")
	}

	var fmMap map[string]interface{}
	if err := yaml.Unmarshal([]byte(fmText), &fmMap); err != nil {
		return zero, nil, fmt.Errorf("failed parsing frontmatter YAML: %w", err)
	}
	if fmMap == nil {
		fmMap = make(map[string]interface{})
	}
	delete(fmMap, "signatures")

	jcsBytes, err := CanonicalizeJCS(fmMap)
	if err != nil {
		return zero, nil, fmt.Errorf("JCS canonicalization failed: %w", err)
	}

	payload := make([]byte, 0, len(jcsBytes)+1+len(body))
	payload = append(payload, jcsBytes...)
	payload = append(payload, '\n')
	payload = append(payload, []byte(body)...)

	return sha256.Sum256(payload), payload, nil
}

// ResolveSignaturePublicKey extracts the 32-byte Ed25519 public key and lowercase hex representation
// from Signature.PublicKey or Signature.KeyID (supporting hex, ssh-ed25519, did:key:z6Mk..., and base64).
func ResolveSignaturePublicKey(sig Signature) (ed25519.PublicKey, string, error) {
	candidates := []string{strings.TrimSpace(sig.PublicKey), strings.TrimSpace(sig.KeyID)}
	for _, cand := range candidates {
		if cand == "" {
			continue
		}
		if strings.HasPrefix(cand, "did:key:z") {
			return ParseDIDKeyEd25519(cand)
		}
		if strings.HasPrefix(cand, "ssh-ed25519 ") {
			return ParseOpenSSHEd25519PublicKey(cand)
		}
		if len(cand) == 64 {
			if raw, err := hex.DecodeString(cand); err == nil && len(raw) == ed25519.PublicKeySize {
				return ed25519.PublicKey(raw), strings.ToLower(cand), nil
			}
		}
		if raw, err := decodeFlexibleBase64(cand); err == nil {
			if len(raw) == ed25519.PublicKeySize {
				return ed25519.PublicKey(raw), hex.EncodeToString(raw), nil
			}
			if _, hexK, sshErr := ParseOpenSSHEd25519PublicKey("ssh-ed25519 " + cand); sshErr == nil {
				pubB, _ := hex.DecodeString(hexK)
				return ed25519.PublicKey(pubB), hexK, nil
			}
		}
	}
	return nil, "", ErrMissingPublicKey
}

func decodeSignatureBytes(rawSig string) ([]byte, error) {
	clean := strings.TrimSpace(rawSig)
	if clean == "" {
		return nil, ErrInvalidSigLength
	}
	if len(clean) == 128 {
		if b, err := hex.DecodeString(clean); err == nil && len(b) == ed25519.SignatureSize {
			return b, nil
		}
	}
	if b, err := decodeFlexibleBase64(clean); err == nil {
		if len(b) == ed25519.SignatureSize {
			return b, nil
		}
		// OpenSSH wire signature blob: [4 len]["ssh-ed25519"][4 len=64][64 sig bytes]
		if len(b) == 4+11+4+ed25519.SignatureSize && string(b[4:15]) == "ssh-ed25519" {
			sigLen := binary.BigEndian.Uint32(b[15:19])
			if int(sigLen) == ed25519.SignatureSize {
				return b[19:], nil
			}
		}
	}
	return nil, ErrInvalidHexSignature
}

func decodeFlexibleBase64(s string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("not valid base64")
}

// VerifyConceptSignatures cryptographically verifies all declared Signature entries on rawContent
// per SPEC.md §7 & §14.2 (over SHA-256(JCS(frontmatter without 'signatures') + "\n" + raw UTF-8 body)).
func VerifyConceptSignatures(rawContent string, sigs []Signature) []error {
	_, errs := EvaluateAuthenticityStatus(rawContent, sigs, nil)
	return errs
}

// EvaluateAuthenticityStatus computes the W3C Data Integrity authenticity status for a concept document
// ("unsigned", "self-signed", "trusted-signer", or "invalid") against an optional list of trusted public keys.
func EvaluateAuthenticityStatus(rawContent string, sigs []Signature, trustedKeys []string) (AuthenticityStatus, []error) {
	if len(sigs) == 0 {
		return AuthUnsigned, nil
	}

	digest, _, err := ComputeConceptSigningDigest(rawContent)
	if err != nil {
		return AuthInvalid, []error{err}
	}

	trustedHex := make(map[string]bool, len(trustedKeys))
	for _, tk := range trustedKeys {
		if _, hexK, kErr := ResolveSignaturePublicKey(Signature{PublicKey: tk}); kErr == nil {
			trustedHex[strings.ToLower(hexK)] = true
		}
	}

	var errs []error
	matchedTrusted := false

	for idx, sig := range sigs {
		alg := strings.ToLower(strings.TrimSpace(sig.Algorithm))
		if alg != "" && alg != "ed25519" && alg != "ssh-ed25519" && alg != "eddsa-jcs-2022" {
			errs = append(errs, fmt.Errorf("signatures[%d]: unsupported signature algorithm '%s'", idx, sig.Algorithm))
			continue
		}

		pubKey, pubHex, keyErr := ResolveSignaturePublicKey(sig)
		if keyErr != nil {
			errs = append(errs, fmt.Errorf("signatures[%d]: %w", idx, keyErr))
			continue
		}

		sigBytes, sigErr := decodeSignatureBytes(sig.Signature)
		if sigErr != nil {
			errs = append(errs, fmt.Errorf("signatures[%d]: %w", idx, sigErr))
			continue
		}

		if !ed25519.Verify(pubKey, digest[:], sigBytes) {
			errs = append(errs, fmt.Errorf("signatures[%d]: Ed25519 cryptographic signature verification failed", idx))
			continue
		}

		if trustedHex[strings.ToLower(pubHex)] {
			matchedTrusted = true
		}
	}

	if len(errs) > 0 {
		return AuthInvalid, errs
	}
	if matchedTrusted {
		return AuthTrustedSigner, nil
	}
	return AuthSelfSigned, nil
}

// MatchesGitHubSSHKey checks if claimedPubKey (either full line, base64 blob, or hex)
// matches any of the user's public keys fetched from https://github.com/<username>.keys.
func MatchesGitHubSSHKey(claimedPubKey string, githubKeysRaw string) (bool, string) {
	cleanClaimed := strings.TrimSpace(claimedPubKey)
	claimedHex := ""
	if strings.HasPrefix(cleanClaimed, "ssh-ed25519 ") {
		if _, h, err := ParseOpenSSHEd25519PublicKey(cleanClaimed); err == nil {
			claimedHex = h
		}
	} else if len(cleanClaimed) == 64 {
		claimedHex = strings.ToLower(cleanClaimed)
	}

	lines := strings.Split(githubKeysRaw, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "ssh-ed25519 ") {
			_, ghHex, err := ParseOpenSSHEd25519PublicKey(trimmed)
			if err == nil {
				if claimedHex != "" && strings.EqualFold(claimedHex, ghHex) {
					return true, ghHex
				}
				fields := strings.Fields(trimmed)
				if len(fields) >= 2 && cleanClaimed == fields[1] {
					return true, ghHex
				}
			}
		}
	}
	return false, ""
}

var githubUserRegex = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?$`)

// VerifyGitHubDID validates a did:github:<username> URI against claimedPubKey and fetched githubKeysRaw.
func VerifyGitHubDID(did string, claimedPubKey string, githubKeysRaw string) (bool, string, string, error) {
	trimmed := strings.TrimSpace(did)
	if !strings.HasPrefix(trimmed, "did:github:") {
		return false, "", "", errors.New("invalid DID scheme: expected prefix 'did:github:'")
	}
	user := strings.TrimPrefix(trimmed, "did:github:")
	if !githubUserRegex.MatchString(user) || strings.Contains(user, "--") {
		return false, user, "", fmt.Errorf("invalid GitHub username '%s' in DID", user)
	}

	matches, hexKey := MatchesGitHubSSHKey(claimedPubKey, githubKeysRaw)
	return matches, user, hexKey, nil
}
