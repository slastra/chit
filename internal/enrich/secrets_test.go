package enrich

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/slastra/chit/internal/protocol"
)

func TestBIP39WordlistIntegrity(t *testing.T) {
	sum := sha256.Sum256([]byte(bip39Raw))
	const officialSHA256 = "2f5eed53a4727b4bf8880d8f3f199efc90e58503646d9ff8eff3a2ed3b24dbda"
	if got := hex.EncodeToString(sum[:]); got != officialSHA256 {
		t.Fatalf("bip39_english.txt sha256 = %s, want %s", got, officialSHA256)
	}
	if n := len(bip39Index()); n != 2048 {
		t.Fatalf("bip39 word count = %d, want 2048", n)
	}
}

func TestScanNoteMustMatch(t *testing.T) {
	cases := []struct {
		name  string
		title string
		body  string
		items []string
		tier  string
		rule  string
	}{
		{
			name: "openssh private key",
			body: "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjE=\n-----END OPENSSH PRIVATE KEY-----",
			tier: "A", rule: "private_key",
		},
		{
			name: "openai project key",
			body: "api key: sk-proj-aBcDeFgHiJkLmNoPqRsTuVwXyZ123456",
			tier: "A", rule: "openai_anthropic_key",
		},
		{
			name: "stripe live key with underscore",
			body: "stripe: sk_" + "live_51NxYzAbCdEfGhIjKlMnOpQrSt",
			tier: "A", rule: "stripe_key",
		},
		{
			name: "github pat",
			body: "ghp_1234567890abcdefghijklmnopqrstuvwxyzABCD",
			tier: "A", rule: "github_token",
		},
		{
			name: "aws key",
			body: "AKIAIOSFODNN7EXAMPLE",
			tier: "A", rule: "aws_key",
		},
		{
			name: "postgres url with password",
			body: "postgres://admin:S3cr3tP4ss@db.internal:5432/app",
			tier: "A", rule: "db_connection_string",
		},
		{
			name: "luhn-valid visa card",
			body: "Backup card: 4532 0151 1283 0366",
			tier: "A", rule: "payment_card",
		},
		{
			name: "us ssn with context",
			body: "Tax info SSN: 123-45-6789",
			tier: "A", rule: "us_ssn",
		},
		{
			name: "valid 12-word bip39 seed phrase",
			body: "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about",
			tier: "A", rule: "bip39_seed",
		},
		{
			name: "numbered valid 12-word bip39 seed phrase",
			body: "1. abandon 2. abandon 3. abandon 4. abandon 5. abandon 6. abandon 7. abandon 8. abandon 9. abandon 10. abandon 11. abandon 12. about",
			tier: "A", rule: "bip39_seed",
		},
		{
			name: "jwt token",
			body: "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U",
			tier: "A", rule: "jwt",
		},
		{
			name:  "wifi password line",
			title: "House Wi-Fi",
			body:  "SSID: MapleHouse_5G\npassword: K9!mPx2qL",
			tier:  "B", rule: "credential_key_value",
		},
		{
			name: "garage gate code",
			body: "Garage gate code: 4829",
			tier: "B", rule: "credential_numeric_code",
		},
		{
			name: "alarm pin",
			body: "Alarm PIN 7391",
			tier: "B", rule: "credential_numeric_code",
		},
		{
			name:  "github backup recovery codes",
			title: "GitHub backup codes",
			body:  "8a4f-2c1e\n9b7d-4e0a\n3f1c-8a2b\n7e5d-1b9c",
			tier:  "B", rule: "recovery_code_list",
		},
		{
			name:  "recovery codes as checklist items",
			title: "2FA Recovery Codes",
			items: []string{"8a4f-2c1e", "9b7d-4e0a", "3f1c-8a2b", "7e5d-1b9c"},
			tier:  "B", rule: "recovery_code_list",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ScanNote(tc.title, tc.body, tc.items, protocol.SensitiveNone)
			if !got.Sensitive {
				t.Fatalf("expected sensitive match (%s/%s), got none", tc.tier, tc.rule)
			}
			if got.Tier != tc.tier || got.Rule != tc.rule {
				t.Fatalf("got (%s/%s), want (%s/%s)", got.Tier, got.Rule, tc.tier, tc.rule)
			}
		})
	}
}

func TestScanNoteMustNotMatch(t *testing.T) {
	cases := []struct {
		name  string
		title string
		body  string
		items []string
	}{
		{
			name: "ssh key reminder",
			body: "Remember to rotate SSH keys next quarter",
		},
		{
			name: "openai pricing note",
			body: "Look into OpenAI API pricing",
		},
		{
			name: "stripe integration note",
			body: "Stripe integration notes",
		},
		{
			name: "postgres install note",
			body: "Install postgres on the new VPS",
		},
		{
			name: "timestamp and luhn-failing order number",
			body: "2026-12-05 14:30:00 order #4829-1920-3841-0012",
		},
		{
			name: "wifi router reset chore",
			body: "Reset the living room Wi-Fi router tomorrow",
		},
		{
			name: "paint swatch number",
			body: "Paint swatch #4829 (eggshell white)",
		},
		{
			name:  "password manager comparison",
			title: "Password manager comparison",
			body:  "1Password vs Bitwarden — check family pricing",
		},
		{
			name:  "family grocery list (12 BIP39 food words across items)",
			title: "Groceries",
			items: []string{"milk", "egg", "bread", "butter", "cheese", "coffee", "sugar", "rice", "onion", "potato", "tomato", "lemon"},
		},
		{
			name: "12 BIP39 words failing checksum in one body",
			body: "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon",
		},
		{
			name:  "marathon recovery plan",
			title: "Marathon recovery plan",
			body:  "Week 4: easy 5k Tuesday, rest Wednesday",
		},
		{
			name: "jwt article url",
			body: "https://example.com/articles/jwt-auth-explained",
		},
		{
			name: "invalid ssn area numbers",
			body: "SSN examples: 000-12-3456, 666-12-3456, 900-12-3456",
		},
		{
			name: "part number shaped like ssn without context",
			body: "Furnace filter part 123-45-6789 at Home Depot",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ScanNote(tc.title, tc.body, tc.items, protocol.SensitiveNone)
			if got.Sensitive {
				t.Fatalf("unexpected match: %+v", got)
			}
		})
	}
}

func TestScanNoteOverrideSkipsTierBOnly(t *testing.T) {
	// Under sensitive == "off", Tier B heuristics are skipped...
	if got := ScanNote("Garage", "Garage gate code: 4829", nil, protocol.SensitiveOff); got.Sensitive {
		t.Fatalf("expected Tier B skipped under off, got %+v", got)
	}
	// ...while Tier A high-confidence secrets still trigger.
	if got := ScanNote("Garage", "sk_" + "live_51NxYzAbCdEfGhIjKlMnOpQrSt", nil, protocol.SensitiveOff); !got.Sensitive || got.Tier != "A" {
		t.Fatalf("expected Tier A match under off, got %+v", got)
	}
}
