// Package fingerprint formats pairing fingerprints and derives display traits
// from public values. It has no access to device keys or persistent storage.
package fingerprint

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	// CatFeatureCount is the number of independent cat features derived from a fingerprint.
	CatFeatureCount = 6

	catDomainPrefix            = "unic/fingerprint-cat/v1\x00"
	localAvatarCatDomainPrefix = "unic/local-device-avatar-cat/v1\x00"
	VerificationQRPrefix       = "unic-fp:v1:"
)

var (
	ErrInvalidFingerprint = errors.New("invalid fingerprint")
	hex32Pattern          = regexp.MustCompile(`^[0-9A-F]{32}$`)
	pairCodeQRPattern     = regexp.MustCompile(`^\d{3}[-\s]?\d{3}$`)
)

// CatFeatures holds five two-bit traits and a three-bit coat for a pixel cat.
type CatFeatures struct {
	Ears      uint8 // 0: Pointed, 1: Round, 2: Folded, 3: Notched
	Eyes      uint8 // 0: Open, 1: Narrowed, 2: Closed, 3: Wink
	Mouth     uint8 // 0: Smile, 1: Open mouth, 2: Tongue out, 3: Straight mouth
	Tail      uint8 // 0: Raised, 1: Straight, 2: Curled, 3: Short
	Accessory uint8 // 0: None, 1: Bell, 2: Scarf, 3: Bow tie
	Coat      uint8 // 0: Solid black, 1: Orange tabby, 2: Black and white, 3: Calico, 4: Silver tabby, 5: Cream, 6: Tortoiseshell, 7: Colorpoint
}

// NormalizeFingerprint strips whitespace and uppercases a 32-hex-char fingerprint.
func NormalizeFingerprint(fp string) (string, error) {
	compact := strings.ToUpper(strings.Join(strings.Fields(fp), ""))
	if !hex32Pattern.MatchString(compact) {
		return "", ErrInvalidFingerprint
	}
	return compact, nil
}

// CatFeaturesFromFingerprint deterministically derives six cat traits from
// the 128-bit fingerprint using SHA-256("unic/fingerprint-cat/v1\x00" || fp_bytes).
func CatFeaturesFromFingerprint(fp string) (CatFeatures, error) {
	compact, err := NormalizeFingerprint(fp)
	if err != nil {
		return CatFeatures{}, err
	}
	raw, err := hex.DecodeString(compact)
	if err != nil || len(raw) != 16 {
		return CatFeatures{}, ErrInvalidFingerprint
	}
	buf := make([]byte, len(catDomainPrefix)+16)
	copy(buf, catDomainPrefix)
	copy(buf[len(catDomainPrefix):], raw)
	return catFeaturesFromDigest(sha256.Sum256(buf)), nil
}

// LocalAvatarCatFeatures derives the local avatar from the stable DeviceID.
func LocalAvatarCatFeatures(deviceID string) (CatFeatures, bool) {
	id := strings.TrimSpace(deviceID)
	if id == "" {
		return CatFeatures{}, false
	}
	return catFeaturesFromDigest(sha256.Sum256([]byte(localAvatarCatDomainPrefix + id))), true
}

func catFeaturesFromDigest(sum [sha256.Size]byte) CatFeatures {
	// The 13th digest bit extends the original two-bit coat index.
	coat := ((sum[1] >> 4) & 3) | ((sum[1] & 8) >> 1)
	return CatFeatures{
		Ears:      (sum[0] >> 6) & 3,
		Eyes:      (sum[0] >> 4) & 3,
		Mouth:     (sum[0] >> 2) & 3,
		Tail:      sum[0] & 3,
		Accessory: (sum[1] >> 6) & 3,
		Coat:      coat,
	}
}

// VerificationQRPayload builds the versioned verification QR payload for a fingerprint.
func VerificationQRPayload(fp string) (string, error) {
	compact, err := NormalizeFingerprint(fp)
	if err != nil {
		return "", err
	}
	return VerificationQRPrefix + compact, nil
}

// VerificationQRStatus describes the outcome of comparing a scanned QR payload
// against the expected local fingerprint.
type VerificationQRStatus string

const (
	VerificationMatch     VerificationQRStatus = "match"
	VerificationMismatch  VerificationQRStatus = "mismatch"
	VerificationWrongCode VerificationQRStatus = "wrong_code"
	VerificationInvalid   VerificationQRStatus = "invalid"
)

// VerifyQRPayload checks a scanned QR string against expectedFP without logging secrets.
func VerifyQRPayload(scanned, expectedFP string) VerificationQRStatus {
	s := strings.TrimSpace(scanned)
	if s == "" {
		return VerificationInvalid
	}
	if strings.HasPrefix(s, "unic-pair:") || pairCodeQRPattern.MatchString(s) {
		return VerificationWrongCode
	}
	if !strings.HasPrefix(s, VerificationQRPrefix) {
		return VerificationInvalid
	}
	scannedFP, err := NormalizeFingerprint(strings.TrimPrefix(s, VerificationQRPrefix))
	if err != nil {
		return VerificationInvalid
	}
	expectedNorm, err := NormalizeFingerprint(expectedFP)
	if err != nil {
		return VerificationInvalid
	}
	if subtle.ConstantTimeCompare([]byte(scannedFP), []byte(expectedNorm)) == 1 {
		return VerificationMatch
	}
	return VerificationMismatch
}

// FormatFingerprintGroups formats a 32-hex-char fingerprint into eight 4-char groups.
func FormatFingerprintGroups(fp string) string {
	compact, err := NormalizeFingerprint(fp)
	if err != nil {
		return fp
	}
	return fmt.Sprintf("%s %s %s %s %s %s %s %s",
		compact[0:4], compact[4:8], compact[8:12], compact[12:16],
		compact[16:20], compact[20:24], compact[24:28], compact[28:32],
	)
}
