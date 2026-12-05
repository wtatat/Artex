package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

const missingCVSS = "Недостаточно данных для оценки CVSS."

var (
	reportVersionPattern = regexp.MustCompile(`^[[:alnum:]][[:alnum:]_.+/-]{0,119}$`)
	reportCommitPattern  = regexp.MustCompile(`^[a-fA-F0-9]{32,64}$`)
	reportLineFragment   = regexp.MustCompile(`^L[0-9]+(?:-L[0-9]+)?$`)
	reportTestIdentifier = regexp.MustCompile(`^(?:[A-Z][a-z]+){4,}$`)
	reportFixtureKey     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,47}$`)
	reportSecretOption   = regexp.MustCompile(`(?im)(?:[A-Za-z0-9_]+_(?:password|passwd|passphrase|pwd|token|key|secret|dsn|cookie)\s*[:=]|--(?:user|password|token|secret|cookie|api-key)(?:\s+|=)|\b(?:pass|sid|session|sessionid|csrf|auth)\s*[:=])[^\r\n]*`)
)

func exportText(text string) string {
	text = redactArtifactCredentials(reportSecretOption.ReplaceAllString(text, "[скрыто]"))
	text = artifactOpaque.ReplaceAllStringFunc(text, func(word string) string {
		if reportTestIdentifier.MatchString(strings.TrimRight(word, ".")) {
			return word
		}
		return "[скрыто]"
	})
	return plainArtifactText(text, 4000)
}

func exportVersion(text string) string {
	text = strings.TrimSpace(text)
	if !reportVersionPattern.MatchString(text) || strings.Contains(text, "//") || artifactToken.MatchString(text) {
		return ""
	}
	if artifactOpaque.MatchString(text) && !reportCommitPattern.MatchString(text) {
		return ""
	}
	return text
}

func exportTestURL(text string) string {
	u, err := url.Parse(strings.TrimSpace(text))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.Opaque != "" || len(text) > 2000 {
		return ""
	}
	if artifactToken.MatchString(u.Hostname()) || strings.ContainsAny(u.Path, "\r\n\t") {
		return ""
	}
	var previous string
	for _, part := range strings.Split(u.Path, "/") {
		isCommit := reportCommitPattern.MatchString(part) && (previous == "blob" || previous == "commit" || previous == "tree" || previous == "raw")
		if !isCommit && (artifactToken.MatchString(part) || artifactOpaque.MatchString(part) || strings.ContainsAny(part, "=:")) {
			return ""
		}
		previous = part
	}
	u.User = nil
	u.RawQuery, u.ForceQuery = "", false
	if !reportLineFragment.MatchString(u.Fragment) {
		u.Fragment, u.RawFragment = "", ""
	}
	return u.String()
}

func NormalizeRegressionTest(test db.RegressionTest) (db.RegressionTest, error) {
	originalURL, originalVersion := strings.TrimSpace(test.TestURL), strings.TrimSpace(test.CodeVersion)
	test.Verification = exportText(test.Verification)
	test.TestURL = exportTestURL(originalURL)
	test.CodeVersion = exportVersion(originalVersion)
	if originalURL != "" && test.TestURL == "" {
		return test, errors.New("Укажите ссылку на регрессионный тест в формате HTTP(S)")
	}
	if originalVersion != "" && test.CodeVersion == "" {
		return test, errors.New("Укажите идентификатор версии кода, например тег или коммит")
	}
	return test, nil
}

func cleanFindingReport(details db.FindingReportDetails) db.FindingReportDetails {
	details.AffectedVersion = exportText(details.AffectedVersion)
	details.Expected = exportText(details.Expected)
	details.Observed = exportText(details.Observed)
	details.Evidence = exportText(details.Evidence)
	details.Impact = exportText(details.Impact)
	details.Remediation = exportText(details.Remediation)
	details.Verification = exportText(details.Verification)
	details.TestURL = exportTestURL(details.TestURL)
	details.CodeVersion = exportVersion(details.CodeVersion)
	details.CVSSReason = exportText(details.CVSSReason)
	return details
}

func NormalizeFindingReport(details db.FindingReportDetails) (db.FindingReportDetails, error) {
	test, err := NormalizeRegressionTest(details.RegressionTest)
	if err != nil {
		return details, err
	}
	details.RegressionTest = test
	details = cleanFindingReport(details)
	cvss, err := normalizeCVSS(details.CVSS)
	if err != nil {
		return details, err
	}
	details.CVSS = cvss
	if cvss == nil && details.CVSSReason == "" {
		details.CVSSReason = missingCVSS
	}
	if cvss != nil {
		details.CVSSReason = ""
	}
	details.Fixture, err = anonymizeRegressionFixture(details.Fixture)
	details.EvidenceVersion = nil
	return details, err
}

func normalizeCVSS(input *db.FindingCVSS) (*db.FindingCVSS, error) {
	if input == nil || input.Score == nil || strings.TrimSpace(input.Version) == "" || strings.TrimSpace(input.Vector) == "" {
		return nil, nil
	}
	value := *input
	value.Version = strings.TrimSpace(value.Version)
	value.Vector = strings.TrimSpace(value.Vector)
	score := *value.Score
	if math.IsNaN(score) || math.IsInf(score, 0) || score < 0 || score > 10 || math.Abs(score*10-math.Round(score*10)) > 1e-8 {
		return nil, errors.New("Оценка CVSS должна быть от 0 до 10 с точностью до одной десятичной цифры")
	}
	if !validCVSSVector(value.Version, value.Vector) {
		return nil, errors.New("Вектор CVSS должен соответствовать указанной версии и включать все базовые метрики")
	}
	return &value, nil
}

// Vector grammar from the FIRST specifications. Score calculation remains
// with the source that supplied the vector and its score.
var cvssMetrics = map[string][]string{
	"2.0": strings.Fields("AV:L,A,N AC:H,M,L Au:M,S,N C:N,P,C I:N,P,C A:N,P,C E:ND,U,POC,F,H RL:ND,OF,TF,W,U RC:ND,UC,UR,C CDP:ND,N,L,LM,MH,H TD:ND,N,L,M,H CR:ND,L,M,H IR:ND,L,M,H AR:ND,L,M,H"),
	"3.1": strings.Fields("AV:N,A,L,P AC:L,H PR:N,L,H UI:N,R S:U,C C:N,L,H I:N,L,H A:N,L,H E:X,H,F,P,U RL:X,U,W,T,O RC:X,C,R,U CR:X,H,M,L IR:X,H,M,L AR:X,H,M,L MAV:X,N,A,L,P MAC:X,L,H MPR:X,N,L,H MUI:X,N,R MS:X,U,C MC:X,N,L,H MI:X,N,L,H MA:X,N,L,H"),
	"4.0": strings.Fields("AV:N,A,L,P AC:L,H AT:N,P PR:N,L,H UI:N,P,A VC:H,L,N VI:H,L,N VA:H,L,N SC:H,L,N SI:H,L,N SA:H,L,N E:X,A,P,U CR:X,H,M,L IR:X,H,M,L AR:X,H,M,L MAV:X,N,A,L,P MAC:X,L,H MAT:X,N,P MPR:X,N,L,H MUI:X,N,P,A MVC:X,N,L,H MVI:X,N,L,H MVA:X,N,L,H MSC:X,N,L,H MSI:X,N,L,H,S MSA:X,N,L,H,S S:X,N,P AU:X,N,Y R:X,A,U,I V:X,D,C RE:X,L,M,H U:X,Clear,Green,Amber,Red"),
}

func validCVSSVector(version, vector string) bool {
	baseCount := 8
	key := version
	switch version {
	case "2.0":
		baseCount = 6
	case "3.0":
		key = "3.1"
	case "3.1":
	case "4.0":
		baseCount = 11
	default:
		return false
	}
	prefix := "CVSS:" + version + "/"
	if version != "2.0" && !strings.HasPrefix(vector, prefix) {
		return false
	}
	remaining := strings.TrimPrefix(vector, prefix)
	items := cvssMetrics[key]
	seen := map[string]bool{}
	last := -1
	for _, part := range strings.Split(remaining, "/") {
		name, value, ok := strings.Cut(part, ":")
		if !ok || seen[name] {
			return false
		}
		index := -1
		for i, item := range items {
			label, values, _ := strings.Cut(item, ":")
			if label == name && strings.Contains(","+values+",", ","+value+",") && !strings.Contains(value, ",") && value != "" {
				index = i
				break
			}
		}
		if index < 0 || (version == "4.0" && index <= last) {
			return false
		}
		last = index
		seen[name] = true
	}
	for _, item := range items[:baseCount] {
		label, _, _ := strings.Cut(item, ":")
		if !seen[label] {
			return false
		}
	}
	return true
}

// The portable fixture retains the data shape, booleans and HTTP status codes.
// Identifiers and values come from a synthetic namespace, never the source.
func anonymizeRegressionFixture(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	const fixtureError = "Фикстура должна быть JSON-объектом или массивом размером до 32 КиБ"
	const fixtureLimit = 32 << 10
	if len(raw) > fixtureLimit {
		return nil, errors.New(fixtureError)
	}
	if !json.Valid(raw) {
		return nil, errors.New(fixtureError)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var root any
	if err := decoder.Decode(&root); err != nil {
		return nil, errors.New(fixtureError)
	}
	switch root.(type) {
	case map[string]any, []any:
	default:
		return nil, errors.New(fixtureError)
	}
	names := map[string]string{}
	numbers := map[json.Number]int{}
	var transform func(any, string, int) (any, error)
	transform = func(value any, key string, depth int) (any, error) {
		if depth > 32 {
			return nil, errors.New("Вложенность фикстуры превышает 32 уровня")
		}
		switch v := value.(type) {
		case map[string]any:
			object := make(map[string]any, len(v))
			normalizedNames := make(map[string]string, len(v))
			keys := sortedArtifactKeys(v)
			for index, name := range keys {
				key := fieldKey(name)
				if sensitiveField(key) || key == "sid" || key == "session" || key == "auth" || key == "pass" {
					continue
				}
				field := name
				if !reportFixtureKey.MatchString(name) || artifactToken.MatchString(name) || artifactOpaque.MatchString(name) {
					field = fmt.Sprintf("fixture_field_%d", index+1)
					for {
						if _, exists := v[field]; !exists {
							break
						}
						field += "_"
					}
				}
				normalizedNames[field] = name
			}
			fields := make([]string, 0, len(normalizedNames))
			for field := range normalizedNames {
				fields = append(fields, field)
			}
			sort.Strings(fields)
			for _, field := range fields {
				child, err := transform(v[normalizedNames[field]], fieldKey(field), depth+1)
				if err != nil {
					return nil, err
				}
				object[field] = child
			}
			return object, nil
		case []any:
			list := make([]any, len(v))
			for i, entry := range v {
				item, err := transform(entry, key, depth+1)
				if err != nil {
					return nil, err
				}
				list[i] = item
			}
			return list, nil
		case string:
			if v == "" {
				return v, nil
			}
			if names[v] == "" {
				names[v] = fmt.Sprintf("sample-%d", len(names)+1)
			}
			return names[v], nil
		case json.Number:
			switch key {
			case "status", "statuscode", "httpstatus", "expectedstatus", "observedstatus":
				if n, err := strconv.Atoi(v.String()); err == nil && n >= 100 && n <= 599 {
					return n, nil
				}
			}
			if numbers[v] == 0 {
				numbers[v] = len(numbers) + 1
			}
			return numbers[v], nil
		default:
			return value, nil
		}
	}
	fixture, err := transform(root, "", 0)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(fixture)
	if len(encoded) > fixtureLimit {
		return nil, errors.New("Обезличенная фикстура превышает 32 КиБ")
	}
	return encoded, err
}
