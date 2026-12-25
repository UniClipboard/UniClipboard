package fingerprint

import "testing"

func TestCatFeaturesFromFingerprintVectors(t *testing.T) {
	cases := []struct {
		name string
		fp   string
		want CatFeatures
	}{
		{
			name: "FP_MAC",
			fp:   "4A8C 2E91 7B30 D6F5 08B1 E49A 53C2 7F6D",
			want: CatFeatures{Ears: 2, Eyes: 0, Mouth: 1, Tail: 1, Accessory: 2, Coat: 1},
		},
		{
			name: "FP_PHONE",
			fp:   "C2D4 7A19 0E5B 86F3 91AA 3D07 B5E2 6C48",
			want: CatFeatures{Ears: 1, Eyes: 2, Mouth: 1, Tail: 1, Accessory: 3, Coat: 3},
		},
		{
			name: "FP_WIN",
			fp:   "9E15 B3D0 62A7 F18C 04E9 AB57 3C86 D1F2",
			want: CatFeatures{Ears: 1, Eyes: 3, Mouth: 1, Tail: 2, Accessory: 3, Coat: 2},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CatFeaturesFromFingerprint(tc.fp)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("CatFeaturesFromFingerprint(%s) = %+v, want %+v", tc.name, got, tc.want)
			}
		})
	}
}

func TestCatFeaturesInvalidFingerprint(t *testing.T) {
	for _, bad := range []string{"", "1234", "ZZZZ 2E91 7B30 D6F5 08B1 E49A 53C2 7F6D"} {
		if _, err := CatFeaturesFromFingerprint(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestVerificationQRPayloadAndVerify(t *testing.T) {
	fp1 := "4A8C 2E91 7B30 D6F5 08B1 E49A 53C2 7F6D"
	fp2 := "C2D4 7A19 0E5B 86F3 91AA 3D07 B5E2 6C48"

	payload, err := VerificationQRPayload(fp1)
	if err != nil {
		t.Fatalf("VerificationQRPayload: %v", err)
	}
	wantPayload := "unic-fp:v1:4A8C2E917B30D6F508B1E49A53C27F6D"
	if payload != wantPayload {
		t.Fatalf("payload = %q, want %q", payload, wantPayload)
	}

	if got := VerifyQRPayload(payload, fp1); got != VerificationMatch {
		t.Fatalf("VerifyQRPayload(match) = %q, want %q", got, VerificationMatch)
	}
	if got := VerifyQRPayload(payload, fp2); got != VerificationMismatch {
		t.Fatalf("VerifyQRPayload(mismatch) = %q, want %q", got, VerificationMismatch)
	}
	if got := VerifyQRPayload("unic-pair:v1:secret", fp1); got != VerificationWrongCode {
		t.Fatalf("VerifyQRPayload(ticket) = %q, want %q", got, VerificationWrongCode)
	}
	if got := VerifyQRPayload("123-456", fp1); got != VerificationWrongCode {
		t.Fatalf("VerifyQRPayload(pair code) = %q, want %q", got, VerificationWrongCode)
	}
	if got := VerifyQRPayload("unic-fp:v2:4A8C2E917B30D6F508B1E49A53C27F6D", fp1); got != VerificationInvalid {
		t.Fatalf("VerifyQRPayload(v2) = %q, want %q", got, VerificationInvalid)
	}
	if got := VerifyQRPayload("unic-fp:v1:not-hex", fp1); got != VerificationInvalid {
		t.Fatalf("VerifyQRPayload(bad hex) = %q, want %q", got, VerificationInvalid)
	}
}
