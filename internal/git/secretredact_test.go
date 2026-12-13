package git

import (
	"strings"
	"testing"
)

func TestRedactSecretsDetectors(t *testing.T) {
	aws := "AKIA" + "IOSFODNN7EXAMPLE"
	out, n := RedactSecrets("k=" + aws + " ok")
	if n != 1 || strings.Contains(out, "AKIA") || !strings.Contains(out, SecretRedactMarker) {
		t.Fatalf("got %q n=%d", out, n)
	}
	pem := "-----BEGIN EC PRIVATE" + " KEY-----\nzzz\n-----END EC PRIVATE" + " KEY-----\ntail"
	out, n = RedactSecrets(pem)
	if n != 1 || strings.Contains(out, "zzz") || !strings.HasSuffix(out, "tail") {
		t.Fatalf("pem: %q n=%d", out, n)
	}
	if out, n = RedactSecrets("plain text"); n != 0 || out != "plain text" {
		t.Fatalf("clean text changed: %q", out)
	}
	if ContainsSecret("password=aaaaaaaaaaaaaaaaaaaa") {
		t.Fatal("entropy floor not applied")
	}
}

// Source: git.secret_scan generic_token detector; a prefixed variable name is the same assignment.
func TestRedactSecretsPrefixedNames(t *testing.T) {
	value := "aB3dE5gH7j" + "K9mN1pQ4rS"
	for name, line := range map[string]string{
		"one prefix":         "DEPLOY_" + "TOKEN=" + value,
		"two prefixes":       "MY_APP_" + "SECRET: " + value,
		"hyphen name":        "aaaaaaaaaaaaaa_auth-" + "token=" + "abcdefghij" + "abcdefghij",
		"bare hyphen name":   "client-" + "secret=" + "aabbccddeeffgghh",
		"bare access name":   "access-" + "token=" + "bbbbdddd" + "ffffgggg",
		"bare auth name":     "auth-" + "token=" + "bbbbddd" + "fffggghhh",
		"password name":      "DEPLOY_" + "PASSWORD=" + value,
		"passwd name":        "DEPLOY_" + "PASSWD=" + value,
		"joined access name": "access" + "token=" + value,
		"joined auth name":   "auth" + "token=" + value,
		"joined client name": "client" + "secret=" + value,
		"digit in prefix":    "S3_" + "SECRET=" + value,
		"hyphen api key":     "api-" + "key=" + value,
	} {
		if !ContainsSecret(line) {
			t.Errorf("%s: not redacted", name)
		}
	}
	for name, line := range map[string]string{
		"longer word":       "tokenizer=" + value,
		"prefix without _":  "mytoken=" + value,
		"low-variety value": "DEPLOY_" + "TOKEN=" + "aaaaaaaaaaaaaaaaaaaa",
	} {
		if ContainsSecret(line) {
			t.Errorf("%s: redacted", name)
		}
	}
}
