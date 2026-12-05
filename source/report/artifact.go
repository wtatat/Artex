package report

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html/charset"
)

const (
	artifactRecordLimit     = 6
	artifactDiagnosticLimit = 8
	maxArtifactDepth        = 128
)

type ArtifactSummary struct {
	Format          string            `json:"format"`
	ResultType      string            `json:"result_type,omitempty"`
	TotalRecords    int               `json:"total_records"`
	IncludedRecords int               `json:"included_records"`
	OmittedRecords  int               `json:"omitted_records"`
	Records         []ArtifactRecord  `json:"records,omitempty"`
	Warnings        []ArtifactWarning `json:"warnings,omitempty"`
	OmittedWarnings int               `json:"omitted_warnings"`
	ParseError      string            `json:"parse_error,omitempty"`
}

type ArtifactRecord struct {
	Number int               `json:"record"`
	Fields map[string]string `json:"fields"`
}

type ArtifactWarning struct {
	Level string `json:"level"`
	Text  string `json:"text"`
	order int
}

// ArtifactFormat recognizes the formats supported by the report. An explicit
// JSON/XML content type takes precedence over a stale filename extension.
func ArtifactFormat(name, mediaType string) string {
	switch media := strings.ToLower(strings.TrimSpace(strings.SplitN(mediaType, ";", 2)[0])); {
	case media == "application/json" || media == "text/json" || strings.HasSuffix(media, "+json"):
		return "JSON"
	case media == "application/xml" || media == "text/xml" || strings.HasSuffix(media, "+xml"):
		return "XML"
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".json":
		return "JSON"
	case ".xml":
		return "XML"
	default:
		return ""
	}
}

// SummarizeArtifact walks the whole file for diagnostics, even after the sample
// of records is full. Only projected fields are eligible for a model request.
func SummarizeArtifact(format string, content []byte, secrets ...string) ArtifactSummary {
	summary := ArtifactSummary{Format: format}
	var root any
	var err error
	switch format {
	case "JSON":
		root, summary.ResultType, err = parseArtifactJSON(content)
	case "XML":
		root, summary.ResultType, err = parseArtifactXML(content)
	default:
		err = errors.New("Поддерживаются только файлы JSON и XML")
	}
	if err != nil {
		summary.ParseError = err.Error()
		return summary
	}
	redactor, err := artifactRedactor(root, secrets)
	if err != nil {
		return ArtifactSummary{Format: format, ParseError: err.Error()}
	}
	summary.ResultType = artifactSafeText(redactor.Replace(summary.ResultType), 100)
	rows := artifactRows(root)
	summary.TotalRecords = len(rows)
	for index, row := range rows {
		if fields := recordFields(row, redactor); len(fields) > 0 {
			summary.Records = append(summary.Records, ArtifactRecord{Number: index + 1, Fields: fields})
			if len(summary.Records) == artifactRecordLimit {
				break
			}
		}
	}
	summary.IncludedRecords = len(summary.Records)
	summary.OmittedRecords = summary.TotalRecords - summary.IncludedRecords

	diagnostics := artifactDiagnostics{redactor: redactor}
	if !diagnostics.visit(root, "", 0) {
		return ArtifactSummary{Format: format, ParseError: fmt.Sprintf("Глубина вложенности %s превышает %d", format, maxArtifactDepth)}
	}
	slices.SortFunc(diagnostics.warnings, func(a, b ArtifactWarning) int { return a.order - b.order })
	summary.Warnings = diagnostics.warnings
	summary.OmittedWarnings = diagnostics.total - len(summary.Warnings)
	return summary
}

func parseArtifactJSON(data []byte) (any, string, error) {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if !utf8.Valid(data) {
		return nil, "", errors.New("Ошибка JSON. Файл содержит некорректный UTF-8")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var root any
	err := decoder.Decode(&root)
	if err == nil {
		var extra any
		if err = decoder.Decode(&extra); err == io.EOF {
			switch value := root.(type) {
			case map[string]any:
				kind := artifactField(value, "resulttype", "type", "kind", "schema")
				if kind == "" {
					kind = "Объект JSON"
				}
				return root, kind, nil
			case []any:
				return root, "Массив JSON", nil
			default:
				return root, "Значение JSON", nil
			}
		}
	}
	offset := max(1, decoder.InputOffset()+1)
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		offset = syntax.Offset
	} else if err == io.ErrUnexpectedEOF {
		offset = int64(len(data))
	}
	return nil, "", fmt.Errorf("Ошибка разбора JSON около байта %d", max(1, offset))
}

type artifactXMLElement struct {
	name     string
	text     strings.Builder
	children map[string][]any
}

func (element *artifactXMLElement) add(name string, value any) {
	if element.children == nil {
		element.children = make(map[string][]any)
	}
	element.children[name] = append(element.children[name], value)
}

func (element *artifactXMLElement) value() any {
	rawText := strings.TrimSpace(element.text.String())
	if len(element.children) == 0 {
		return rawText
	}
	result := make(map[string]any, len(element.children)+1)
	for key, values := range element.children {
		if len(values) == 1 {
			result[key] = values[0]
		} else {
			result[key] = values
		}
	}
	if _, found := result["message"]; rawText != "" && !found {
		result["message"] = rawText
	}
	return result
}

func parseArtifactXML(data []byte) (any, string, error) {
	var reader io.Reader = bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))
	var utf16Encoding string
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		utf16Encoding, reader = "utf-16le", bytes.NewReader(data[2:])
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		utf16Encoding, reader = "utf-16be", bytes.NewReader(data[2:])
	case bytes.HasPrefix(data, []byte{'<', 0}):
		utf16Encoding = "utf-16le"
	case bytes.HasPrefix(data, []byte{0, '<'}):
		utf16Encoding = "utf-16be"
	}
	if utf16Encoding != "" {
		var err error
		reader, err = charset.NewReaderLabel(utf16Encoding, reader)
		if err != nil {
			return nil, "", errors.New("Ошибка кодировки XML")
		}
	}
	decoder := xml.NewDecoder(reader)
	decoder.CharsetReader = func(label string, input io.Reader) (io.Reader, error) {
		label = strings.ToLower(label)
		if utf16Encoding != "" && (label == utf16Encoding || label == "utf-16") {
			return input, nil
		}
		return charset.NewReaderLabel(label, input)
	}
	var stack []*artifactXMLElement
	var root any
	var name string
	for {
		token, err := decoder.Token()
		if err == io.EOF && name != "" && len(stack) == 0 {
			return root, name, nil
		}
		if err != nil {
			break
		}
		switch value := token.(type) {
		case xml.StartElement:
			if len(stack) == 0 && name != "" {
				return nil, "", errors.New("Ошибка разбора XML. Обнаружен второй корневой элемент")
			}
			if len(stack) >= maxArtifactDepth {
				return nil, "", fmt.Errorf("Глубина вложенности XML превышает %d", maxArtifactDepth)
			}
			element := &artifactXMLElement{name: value.Name.Local}
			for _, attr := range value.Attr {
				if attr.Name.Space != "xmlns" && attr.Name.Local != "xmlns" {
					element.add(attr.Name.Local, attr.Value)
				}
			}
			stack = append(stack, element)
		case xml.CharData:
			if len(stack) != 0 {
				stack[len(stack)-1].text.Write(value)
			} else if len(bytes.TrimSpace(value)) != 0 {
				return nil, "", errors.New("Ошибка разбора XML. Текст за пределами корневого элемента")
			}
		case xml.EndElement:
			element := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				root, name = element.value(), element.name
			} else {
				stack[len(stack)-1].add(element.name, element.value())
			}
		case xml.Directive:
			// Ignore DTD declarations. The decoder resolves only built-in entities.
		}
	}
	line, _ := decoder.InputPos()
	return nil, "", fmt.Errorf("Ошибка разбора XML около строки %d", line)
}

func sortedArtifactKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func fieldKey(key string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, key)
}

func scalarText(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	case bool:
		if v {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

func artifactField(row map[string]any, names ...string) string {
	keys := sortedArtifactKeys(row)
	for _, name := range names {
		for _, key := range keys {
			if fieldKey(key) == name {
				if text := strings.TrimSpace(scalarText(row[key])); text != "" {
					return text
				}
			}
		}
	}
	return ""
}

func artifactRows(root any) []any {
	if rows, ok := root.([]any); ok {
		return rows
	}
	if rows, found := artifactCollection(root, 0); found {
		return rows
	}
	if v, ok := root.(map[string]any); root == nil || (ok && len(v) == 0) {
		return nil
	}
	return []any{root}
}

func artifactCollection(root any, depth int) ([]any, bool) {
	m, ok := root.(map[string]any)
	if !ok || depth > 5 {
		return nil, false
	}
	var selected, fallback []any
	var found, hasFallback bool
	for _, key := range sortedArtifactKeys(m) {
		k := fieldKey(key)
		if sensitiveField(k) || diagnosticField(k) != "" {
			continue
		}
		value := m[key]
		switch k {
		case "records", "results", "items", "entries", "rows", "checks", "events", "observations", "data", "report":
			if entries, ok := value.([]any); ok {
				selected, found = append(selected, entries...), true
			} else if nested, ok := artifactCollection(value, depth+1); ok {
				selected, found = append(selected, nested...), true
			}
		case "record", "result", "item", "entry", "row", "check", "event", "observation":
			if entries, ok := value.([]any); ok {
				selected = append(selected, entries...)
			} else {
				selected = append(selected, value)
			}
			found = true
		default:
			if entries, ok := value.([]any); ok {
				fallback, hasFallback = append(fallback, entries...), true
			}
		}
	}
	if found {
		return selected, true
	}
	return fallback, hasFallback
}

func recordFields(row any, redactor *strings.Replacer) map[string]string {
	m, ok := row.(map[string]any)
	if !ok || sensitiveField(fieldKey(artifactField(m, "key", "name", "field", "parameter"))) {
		return nil
	}
	fields := make(map[string]string)
	for _, key := range []string{"title", "name", "status", "severity", "code", "message", "summary"} {
		if len(fields) == 4 {
			break
		}
		if value := artifactSafeText(redactor.Replace(artifactField(m, key)), 160); value != "" {
			fields[key] = value
		}
	}
	return fields
}

func diagnosticField(key string) string {
	switch key {
	case "warnings", "warning", "warn", "alerts", "alert", "diagnostics", "diagnostic":
		return "warning"
	case "errors", "error", "failures", "failure":
		return "error"
	case "critical", "fatal":
		return "critical"
	default:
		return ""
	}
}

func diagnosticLevel(value string) string {
	switch fieldKey(value) {
	case "warning", "warn", "medium", "alert":
		return "warning"
	case "error", "failed", "failure", "high":
		return "error"
	case "critical", "crit", "fatal", "emergency":
		return "critical"
	}
	return ""
}

func diagnosticRank(level string) int {
	switch level {
	case "critical":
		return 3
	case "error":
		return 2
	case "warning":
		return 1
	default:
		return 0
	}
}

type artifactDiagnostics struct {
	redactor *strings.Replacer
	total    int
	warnings []ArtifactWarning
}

func (d *artifactDiagnostics) add(level, message string) {
	message = artifactSafeText(d.redactor.Replace(message), 320)
	if message == "" {
		return
	}
	d.total++
	next := ArtifactWarning{Level: level, Text: message, order: d.total}
	if len(d.warnings) < artifactDiagnosticLimit {
		d.warnings = append(d.warnings, next)
		return
	}
	lowest := 0
	for i, entry := range d.warnings {
		rank, prev := diagnosticRank(entry.Level), d.warnings[lowest]
		if rank < diagnosticRank(prev.Level) || (rank == diagnosticRank(prev.Level) && entry.order < prev.order) {
			lowest = i
		}
	}
	if diagnosticRank(level) >= diagnosticRank(d.warnings[lowest].Level) {
		d.warnings[lowest] = next
	}
}

func (d *artifactDiagnostics) visit(root any, level string, depth int) bool {
	if depth > maxArtifactDepth {
		return false
	}
	switch value := root.(type) {
	case map[string]any:
		if sensitiveField(fieldKey(artifactField(value, "key", "name", "field", "parameter"))) {
			return true
		}
		rank := level
		for _, field := range []string{"severity", "level", "status"} {
			candidate := diagnosticLevel(artifactField(value, field))
			if diagnosticRank(candidate) > diagnosticRank(rank) {
				rank = candidate
			}
		}
		if rank != "" {
			d.add(rank, artifactField(value, "message", "msg", "summary", "description", "detail", "title", "text", "reason"))
		}
		for _, key := range sortedArtifactKeys(value) {
			k := fieldKey(key)
			childLevel := diagnosticField(k)
			if childLevel == "" {
				switch k {
				case "items", "entries", "details", "messages", "records":
					childLevel = level
				}
			}
			if !sensitiveField(k) && !d.visit(value[key], childLevel, depth+1) {
				return false
			}
		}
	case []any:
		for _, item := range value {
			if !d.visit(item, level, depth+1) {
				return false
			}
		}
	case string:
		if match := artifactDiagnosticPreamble.FindStringSubmatch(value); len(match) > 0 {
			if candidate := diagnosticLevel(match[1]); diagnosticRank(candidate) > diagnosticRank(level) {
				level = candidate
			}
		}
		if level != "" {
			d.add(level, value)
		}
	}
	return true
}

var (
	artifactDiagnosticPreamble = regexp.MustCompile(`(?i)^\s*\[?(warning|warn|error|critical|fatal)(?:\]\s*|\s*:)`)
	artifactPEM                = regexp.MustCompile(`(?is)-----BEGIN [^-\r\n]*PRIVATE KEY-----.*?(?:-----END [^-\r\n]*PRIVATE KEY-----|$)`)
	artifactCredential         = regexp.MustCompile(`(?is)(?:\b(?:password|passwd|passphrase|pwd|secret|credential|credentials|(?:client|api|access|refresh|session|id|auth|private)[ _-]*(?:key|token|secret)|(?:set[ _-]*)?cookie|(?:proxy[ _-]*)?authorization|x[ _-]*api[ _-]*key|connection[ _-]*string|token|dsn)|пароль|секрет|токен)[\x22']?\s*(?::|=|\bis\b).*`)
	artifactAuth               = regexp.MustCompile(`(?i)\b(?:bearer|basic)\s+[a-z0-9._+/=-]+`)
	artifactURL                = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s<>"']+`)
	artifactToken              = regexp.MustCompile(`\b(?:sk-[a-zA-Z0-9_-]+|gh[pousr]_[a-zA-Z0-9_]+|github_pat_[a-zA-Z0-9_]+|xox[a-z]-[a-zA-Z0-9-]+|(?:AKIA|ASIA)[A-Z0-9]{16}|eyJ[a-zA-Z0-9._=-]+)\b`)
	artifactOpaque             = regexp.MustCompile(`[a-zA-Z0-9_+/=.-]{32,}`)
)

func sensitiveField(key string) bool {
	if key == "" {
		return false
	}
	for _, part := range []string{"password", "passwd", "passphrase", "secret", "token", "authorization", "cookie", "apikey", "credential", "privatekey", "connectionstring", "sessionid", "csrf", "пароль", "секрет", "токен"} {
		if strings.Contains(key, part) {
			return true
		}
	}
	return key == "pwd" || key == "dsn"
}

// ArtifactSafeText is used only for the small set of fields retained by the
// projection. Drop credentials and untrusted URLs before measuring or clipping.
func artifactRedactor(root any, configured []string) (*strings.Replacer, error) {
	secrets := make(map[string]bool)
	for _, value := range configured {
		if value != "" {
			secrets[value] = true
		}
	}
	var totalBytes int
	var collect func(any, bool, int) bool
	collect = func(node any, sensitive bool, depth int) bool {
		if depth > maxArtifactDepth {
			return false
		}
		switch value := node.(type) {
		case map[string]any:
			namedSecret := sensitiveField(fieldKey(artifactField(value, "key", "name", "field", "parameter")))
			for key, child := range value {
				name := fieldKey(key)
				fieldIsSecret := sensitiveField(name) || (namedSecret && (name == "value" || name == "content" || name == "message"))
				if !collect(child, sensitive || fieldIsSecret, depth+1) {
					return false
				}
			}
		case []any:
			for _, child := range value {
				if !collect(child, sensitive, depth+1) {
					return false
				}
			}
		default:
			if sensitive {
				text := strings.TrimSpace(scalarText(value))
				if len(text) >= 4 && !secrets[text] {
					totalBytes += len(text)
					if totalBytes > 128<<10 || len(secrets) >= 1024 {
						return false
					}
					secrets[text] = true
				}
			}
		}
		return true
	}
	if !collect(root, false, 0) {
		return nil, errors.New("Не удалось безопасно сократить файл. Превышен предел вложенности или объёма секретов")
	}
	values := make([]string, 0, len(secrets))
	for value := range secrets {
		values = append(values, value)
	}
	slices.SortFunc(values, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	pairs := make([]string, 0, 2*len(values))
	for _, value := range values {
		pairs = append(pairs, value, "[скрыто]")
	}
	return strings.NewReplacer(pairs...), nil
}

func ArtifactSafeText(value string, limit int, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			value = strings.ReplaceAll(value, secret, "[скрыто]")
		}
	}
	return artifactSafeText(value, limit)
}

func artifactSafeText(value string, limit int) string {
	value = artifactOpaque.ReplaceAllString(redactArtifactCredentials(value), "[скрыто]")
	return plainArtifactText(value, limit)
}

func redactArtifactCredentials(value string) string {
	value = artifactPEM.ReplaceAllString(value, "[скрыто]")
	value = artifactCredential.ReplaceAllString(value, "[скрыто]")
	value = artifactAuth.ReplaceAllString(value, "[скрыто]")
	value = artifactURL.ReplaceAllString(value, "[URL скрыт]")
	return artifactToken.ReplaceAllString(value, "[скрыто]")
}

func plainArtifactText(value string, limit int) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, value)
	value = strings.Join(strings.Fields(value), " ")
	if runes := []rune(value); len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return value
}
