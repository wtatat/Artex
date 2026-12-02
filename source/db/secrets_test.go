package db

import (
	"bytes"
	"strings"
	"testing"
)

func TestPostgresSecretsAuthenticateValuesAndColumns(t *testing.T) {
	box, err := newSecretBox(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	wrongBox, err := newSecretBox(bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		column secretColumn
		value  string
	}{
		{colLLMKey, "fixture-key"}, {colMCPEnv, `{"token":"fixture-key"}`},
	} {
		sealed, err := box.seal(tc.column, tc.value)
		if err != nil {
			t.Fatal(err)
		}
		again, err := box.seal(tc.column, tc.value)
		if err != nil || sealed == again || strings.Contains(sealed, "fixture-key") {
			t.Fatal("expected different authenticated ciphertexts")
		}
		if got, encrypted, err := box.open(tc.column, sealed); got != tc.value || !encrypted || err != nil {
			t.Fatalf("round trip failed: %v", err)
		}
		if _, _, err := wrongBox.open(tc.column, sealed); err == nil {
			t.Fatal("a different key decrypted the secret")
		}
		other := tc.column
		other.name += "_other"
		if _, _, err := box.open(other, sealed); err == nil {
			t.Fatal("ciphertext accepted in a different column")
		}
	}
	if _, _, err := box.open(colMCPEnv, `{"__artex_enc":"broken"}`); err == nil {
		t.Fatal("malformed encrypted envelope accepted")
	}
}
