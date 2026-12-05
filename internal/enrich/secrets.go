package enrich

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/slastra/chit/internal/protocol"
)

// ScanResult reports whether a note tripped the local secret scanner.
type ScanResult struct {
	Sensitive bool
	Tier      string // "A" or "B"
	Rule      string
}

var (
	rePrivateKey    = regexp.MustCompile(`-----BEGIN (?:RSA |EC |DSA |OPENSSH |PGP )?PRIVATE KEY-----`)
	reOpenAIKey     = regexp.MustCompile(`\bsk-(?:proj-|ant-)?[A-Za-z0-9_-]{20,}\b`)
	reStripeKey     = regexp.MustCompile(`\b(?:sk_live_|sk_test_|rk_live_|rk_test_)[A-Za-z0-9]{20,}\b`)
	reGitHubToken   = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})\b`)
	reAWSKey        = regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)
	reGoogleAPIKey  = regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)
	reSlackToken    = regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z-]{10,}\b`)
	reJWT           = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)
	reConnString    = regexp.MustCompile(`\b(?:postgres(?:ql)?|mysql|mongodb(?:\+srv)?|redis|amqp)://[^/\s:@]+:[^/\s@]{4,}@`)
	reCardCandidate = regexp.MustCompile(`(?:^|[^0-9A-Za-z])(\d(?:[\d -]{11,21}\d))(?:$|[^0-9A-Za-z])`)
	reSSN           = regexp.MustCompile(`\b(\d{3})-(\d{2})-(\d{4})\b`)
	reSSNContext    = regexp.MustCompile(`(?i)\b(?:ssn|social\s+security|tin|tax\s*id|ein)\b`)

	// Tier B keyword & value patterns.
	reCredKeyword = regexp.MustCompile(`(?i)\b(?:password|passwd|passcode|pin|wi-?fi|wpa2?|2fa|totp|backup\s+codes?|recovery\s+(?:codes?|keys?)|alarm\s+code|gate\s+code|safe\s+combo|routing(?:\s+number)?|account\s+number|cvv|secret\s+key)\b`)
	reNumericCode = regexp.MustCompile(`(?i)\b(?:pin|passcode|alarm\s+code|gate\s+code|safe(?:\s+combo)?|cvv|routing(?:\s+number)?|account\s+number)\b\s*[:=#-]?\s*(\d{4,12})\b`)
	reKeyValue    = regexp.MustCompile(`(?i)\b(?:password|passwd|passcode|pin|wi-?fi|wpa2?|2fa|totp|secret\s+key|alarm\s+code|gate\s+code|safe\s+combo|recovery\s+key)\b\s*[:=]\s*([^\s,;]+)`)
	reRecoveryTok = regexp.MustCompile(`^[A-Za-z0-9]{4,5}-[A-Za-z0-9]{4,5}(?:-[A-Za-z0-9]{4,5})?$`)
	reURL         = regexp.MustCompile(`(?i)^https?://`)
)

// ScanNote inspects a note's title, body and checklist items locally (zero
// network). When sensitive == "off" (owner override), Tier B heuristics are
// skipped while Tier A high-confidence secret patterns still trigger.
func ScanNote(title, body string, items []string, sensitive string) ScanResult {
	fields := make([]string, 0, 2+len(items))
	if title != "" {
		fields = append(fields, title)
	}
	if body != "" {
		fields = append(fields, body)
	}
	for _, it := range items {
		if it != "" {
			fields = append(fields, it)
		}
	}

	// Tier A: high-confidence rules (always active, even under "off").
	fullText := strings.Join(fields, "\n")
	if res := scanTierA(fullText, fields); res.Sensitive {
		return res
	}

	// Tier B: credential heuristics (skipped if owner explicitly set "off").
	if sensitive == protocol.SensitiveOff {
		return ScanResult{}
	}
	return scanTierB(title, body, items, fullText)
}

func scanTierA(fullText string, fields []string) ScanResult {
	tierARegexes := []struct {
		rule string
		re   *regexp.Regexp
	}{
		{"private_key", rePrivateKey},
		{"openai_anthropic_key", reOpenAIKey},
		{"stripe_key", reStripeKey},
		{"github_token", reGitHubToken},
		{"aws_key", reAWSKey},
		{"google_api_key", reGoogleAPIKey},
		{"slack_token", reSlackToken},
		{"jwt", reJWT},
		{"db_connection_string", reConnString},
	}
	for _, r := range tierARegexes {
		if r.re.MatchString(fullText) {
			return ScanResult{Sensitive: true, Tier: "A", Rule: r.rule}
		}
	}
	if hasPaymentCard(fullText) {
		return ScanResult{Sensitive: true, Tier: "A", Rule: "payment_card"}
	}
	if hasUSSSN(fullText) {
		return ScanResult{Sensitive: true, Tier: "A", Rule: "us_ssn"}
	}
	// Check BIP39 independently per field so a checklist (e.g. groceries) is
	// never concatenated into a 12-word phrase.
	for _, f := range fields {
		if hasBIP39SeedPhrase(f) {
			return ScanResult{Sensitive: true, Tier: "A", Rule: "bip39_seed"}
		}
	}
	return ScanResult{}
}

func scanTierB(title, body string, items []string, fullText string) ScanResult {
	if !reCredKeyword.MatchString(fullText) {
		return ScanResult{}
	}

	// 1. Direct numeric codes after PIN / gate / alarm / CVV / routing keywords.
	lines := make([]string, 0, 1+len(items)+strings.Count(body, "\n")+1)
	if title != "" {
		lines = append(lines, title)
	}
	if body != "" {
		lines = append(lines, strings.Split(body, "\n")...)
	}
	lines = append(lines, items...)

	for _, line := range lines {
		if reNumericCode.MatchString(line) {
			return ScanResult{Sensitive: true, Tier: "B", Rule: "credential_numeric_code"}
		}
		if matches := reKeyValue.FindAllStringSubmatch(line, -1); len(matches) > 0 {
			for _, m := range matches {
				if looksLikeSecretValue(m[1]) {
					return ScanResult{Sensitive: true, Tier: "B", Rule: "credential_key_value"}
				}
			}
		}
	}

	// 2. Title names credentials + any body/item line is a key:value with a secret-like value.
	if reCredKeyword.MatchString(title) {
		for _, line := range lines[1:] {
			if idx := strings.IndexAny(line, ":="); idx > 0 {
				val := strings.TrimSpace(line[idx+1:])
				if val != "" {
					tok := strings.Fields(val)[0]
					if looksLikeSecretValue(tok) {
						return ScanResult{Sensitive: true, Tier: "B", Rule: "credential_title_kv"}
					}
				}
			}
		}
	}

	// 3. Lists of >= 4 recovery / backup codes (e.g. abcd-1234).
	codeCount := 0
	for _, line := range lines {
		tok := strings.TrimSpace(line)
		tok = strings.TrimLeft(tok, "-*• ")
		if reRecoveryTok.MatchString(tok) && hasDigit(tok) {
			codeCount++
			if codeCount >= 4 {
				return ScanResult{Sensitive: true, Tier: "B", Rule: "recovery_code_list"}
			}
		}
	}
	return ScanResult{}
}

func hasPaymentCard(text string) bool {
	for _, m := range reCardCandidate.FindAllStringSubmatch(text, -1) {
		digits := stripNonDigits(m[1])
		if len(digits) < 13 || len(digits) > 19 {
			continue
		}
		if isKnownCardIIN(digits) && validLuhn(digits) {
			return true
		}
	}
	return false
}

func stripNonDigits(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func isKnownCardIIN(d string) bool {
	if len(d) < 4 {
		return false
	}
	switch {
	case d[0] == '4': // Visa
		return len(d) == 13 || len(d) == 16 || len(d) == 19
	case strings.HasPrefix(d, "34") || strings.HasPrefix(d, "37"): // Amex
		return len(d) == 15
	case strings.HasPrefix(d, "6011") || strings.HasPrefix(d, "65"): // Discover
		return len(d) == 16
	}
	p2, _ := strconv.Atoi(d[:2])
	if p2 >= 51 && p2 <= 55 { // Mastercard
		return len(d) == 16
	}
	p4, _ := strconv.Atoi(d[:4])
	if p4 >= 2221 && p4 <= 2720 { // Mastercard 2-series
		return len(d) == 16
	}
	return false
}

func validLuhn(digits string) bool {
	sum := 0
	dbl := false
	for i := len(digits) - 1; i >= 0; i-- {
		n := int(digits[i] - '0')
		if dbl {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
		dbl = !dbl
	}
	return sum%10 == 0
}

func hasUSSSN(text string) bool {
	if !reSSNContext.MatchString(text) {
		return false
	}
	for _, m := range reSSN.FindAllStringSubmatch(text, -1) {
		area, _ := strconv.Atoi(m[1])
		group, _ := strconv.Atoi(m[2])
		serial, _ := strconv.Atoi(m[3])
		if area == 0 || area == 666 || area >= 900 || group == 0 || serial == 0 {
			continue
		}
		return true
	}
	return false
}

func looksLikeSecretValue(tok string) bool {
	tok = strings.Trim(tok, `"'.,;()`)
	if len(tok) < 6 || reURL.MatchString(tok) {
		return false
	}
	var hasLower, hasUpper, hasNum, hasSym bool
	for _, r := range tok {
		switch {
		case unicode.IsLower(r):
			hasLower = true
		case unicode.IsUpper(r):
			hasUpper = true
		case unicode.IsDigit(r):
			hasNum = true
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			hasSym = true
		}
	}
	classes := 0
	for _, ok := range []bool{hasLower, hasUpper, hasNum, hasSym} {
		if ok {
			classes++
		}
	}
	// Require either mixed character classes including digits/symbols or high
	// Shannon entropy so plain English words ("comparison", "Bitwarden") don't trip.
	if (hasNum || hasSym) && classes >= 2 {
		return true
	}
	return len(tok) >= 10 && shannonEntropy(tok) >= 3.3 && classes >= 2
}

func shannonEntropy(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	counts := map[rune]int{}
	n := 0
	for _, r := range s {
		counts[r]++
		n++
	}
	var h float64
	fn := float64(n)
	for _, c := range counts {
		p := float64(c) / fn
		h -= p * math.Log2(p)
	}
	return h
}

func hasDigit(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			return true
		}
	}
	return false
}
