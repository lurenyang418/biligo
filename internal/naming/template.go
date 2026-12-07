package naming

import (
	"bytes"
	"fmt"
	"html"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"time"
	"unicode/utf8"
)

var fieldName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func compile(pattern string) (*template.Template, error) {
	if len(pattern) > 4096 {
		return nil, fmt.Errorf("模板超过 4096 字节")
	}
	var translated strings.Builder
	var blocks []string
	for {
		literal, rest, found := strings.Cut(pattern, "{{")
		// Quote template literals so stray delimiters cannot become Go actions.
		fmt.Fprintf(&translated, "{{%q}}", literal)
		if !found {
			break
		}
		end := "}}"
		if strings.HasPrefix(rest, "{") {
			rest, end = rest[1:], "}}}"
		}
		action, remaining, ok := strings.Cut(rest, end)
		if !ok {
			return nil, fmt.Errorf("模板标签未闭合")
		}
		pattern = remaining
		fields := strings.Fields(action)
		if len(fields) == 0 {
			return nil, fmt.Errorf("模板标签为空")
		}
		switch {
		case strings.HasPrefix(fields[0], "!"):
			continue
		case len(fields) == 1 && fields[0] == "else":
			translated.WriteString("{{else}}")
		case len(fields) == 1 && (fields[0] == "/if" || fields[0] == "/unless"):
			if len(blocks) == 0 || blocks[len(blocks)-1] != fields[0][1:] {
				return nil, fmt.Errorf("模板条件标签不匹配")
			}
			blocks = blocks[:len(blocks)-1]
			translated.WriteString("{{end}}")
		case len(fields) == 2 && fieldName.MatchString(fields[1]) && fields[0] == "#if":
			blocks = append(blocks, "if")
			fmt.Fprintf(&translated, "{{if .%s}}", fields[1])
		case len(fields) == 2 && fieldName.MatchString(fields[1]) && fields[0] == "#unless":
			blocks = append(blocks, "unless")
			fmt.Fprintf(&translated, "{{if not .%s}}", fields[1])
		case len(fields) == 1 && fieldName.MatchString(fields[0]):
			fmt.Fprintf(&translated, "{{value .%s}}", fields[0])
		case len(fields) == 3 && (fields[0] == "truncate" || fields[0] == "truncate_bytes") && fieldName.MatchString(fields[1]):
			n, err := strconv.ParseUint(fields[2], 10, 16)
			if err != nil || n > 4096 {
				return nil, fmt.Errorf("截断长度无效")
			}
			fmt.Fprintf(&translated, "{{%s .%s %d}}", fields[0], fields[1], n)
		default:
			return nil, fmt.Errorf("模板只支持字段、if、unless、truncate 和 truncate_bytes")
		}
	}
	return template.New("path").Option("missingkey=zero").Funcs(template.FuncMap{
		"value": valueText,
		"truncate": func(value any, maxRunes int) string {
			runes := []rune(valueText(value))
			return string(runes[:min(len(runes), maxRunes)])
		},
		"truncate_bytes": func(value any, n int) string { return clipBytes(valueText(value), n) },
	}).Parse(translated.String())
}

func valueText(value any) string {
	if value == nil {
		return ""
	}
	return safeComponent(html.UnescapeString(fmt.Sprint(value)))
}

func clipBytes(value string, n int) string {
	if len(value) <= n {
		return value
	}
	for n > 0 && !utf8.RuneStart(value[n]) {
		n--
	}
	return value[:n]
}

func safeComponent(value string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, value))
}

func renderPath(pattern string, fields map[string]any, directory bool) (string, error) {
	tmpl, err := compile(pattern)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, fields); err != nil {
		return "", err
	}
	text := strings.TrimSpace(out.String())
	if text == "" {
		return "", nil
	}
	parts := strings.Split(strings.ReplaceAll(text, "\\", "/"), "/")
	if len(parts) > 12 || !directory && len(parts) != 1 {
		return "", fmt.Errorf("无效的文件名或目录层级")
	}
	for i, part := range parts {
		name := strings.TrimRight(clipBytes(safeComponent(part), 180), ". ")
		if name == "" {
			return "", fmt.Errorf("无效的文件名或目录")
		}
		parts[i] = name
	}
	return filepath.Join(parts...), nil
}

var timeTokens = map[byte]string{'Y': "2006", 'y': "06", 'm': "01", 'd': "02", 'H': "15", 'M': "04", 'S': "05",
	'F': time.DateOnly, 'T': time.TimeOnly, 'z': "-0700", 'b': "Jan", 'B': "January", 'e': "_2", 'R': "15:04"}

func formatTime(value time.Time, pattern string) (string, error) {
	if pattern == "" {
		pattern = "%Y%m%d%H%M%S"
	}
	var out strings.Builder
	for i := 0; i < len(pattern); i++ {
		if pattern[i] != '%' {
			out.WriteByte(pattern[i])
			continue
		}
		i++
		if i == len(pattern) {
			return "", fmt.Errorf("时间格式中存在未闭合的 %%")
		}
		if pattern[i] == '%' {
			out.WriteByte('%')
		} else if layout, ok := timeTokens[pattern[i]]; ok {
			out.WriteString(value.Format(layout))
		} else {
			return "", fmt.Errorf("不支持的时间格式指令 %%%c", pattern[i])
		}
	}
	if value.IsZero() {
		return "", nil
	}
	return out.String(), nil
}
