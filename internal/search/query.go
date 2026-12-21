package search

import (
	"fmt"
	"regexp"
	"strings"
)

// KnownFields 是支持显式前缀限定的元数据字段。
var KnownFields = []string{
	"name",
	"path",
	"remote",
	"branch",
	"commit",
	"author",
	"note",
	"group",
	"tag",
}

// Clause 表示解析后的单个检索子句。
type Clause struct {
	Raw     string
	Neg     bool
	Field   string // 空串表示匹配所有（或 Options.Fields 限定的）字段；"is" 表示状态谓词
	Value   string
	IsRegex bool
	Re      *regexp.Regexp
}

// Query 表示一条完整的元数据检索表达式（子句之间为 AND 关系）。
type Query struct {
	Raw     string
	Clauses []Clause
}

// Parse 解析元数据 grep 表达式。
// 支持空格 AND、单/双引号短语、字段限定 (field:val)、状态谓词 (is:dirty)、
// 否定前缀 (-clause)、正则模式 (forceRegex 或 /pattern/)。
func Parse(raw string, forceRegex bool) (*Query, error) {
	q := &Query{Raw: strings.TrimSpace(raw)}
	tokens := tokenize(q.Raw)
	if len(tokens) == 0 {
		return q, nil
	}

	for _, rawTok := range tokens {
		tok := rawTok
		cl := Clause{Raw: rawTok}

		if strings.HasPrefix(tok, "-") && len(tok) > 1 {
			cl.Neg = true
			tok = tok[1:]
		}

		if f, v, ok := splitFieldPrefix(tok); ok {
			cl.Field = f
			cl.Value = v
		} else {
			cl.Value = tok
		}

		if cl.Field != "is" {
			val := cl.Value
			isRe := forceRegex
			if len(val) >= 2 && strings.HasPrefix(val, "/") && strings.HasSuffix(val, "/") {
				isRe = true
				val = val[1 : len(val)-1]
			}
			cl.Value = val
			cl.IsRegex = isRe
			if isRe && val != "" {
				re, err := regexp.Compile("(?i)" + val)
				if err != nil {
					return nil, fmt.Errorf("无效正则表达式 %q: %w", val, err)
				}
				cl.Re = re
			}
		} else {
			cl.Value = strings.ToLower(strings.TrimSpace(cl.Value))
		}

		if cl.Value == "" {
			continue
		}
		q.Clauses = append(q.Clauses, cl)
	}
	return q, nil
}

// NeedsDupes 返回查询是否依赖重复副本判断。
func (q *Query) NeedsDupes() bool {
	if q == nil {
		return false
	}
	for _, cl := range q.Clauses {
		if cl.Field == "is" && (cl.Value == "dupe" || cl.Value == "dupes" || cl.Value == "duplicate") {
			return true
		}
	}
	return false
}

func splitFieldPrefix(tok string) (field, val string, ok bool) {
	idx := strings.IndexByte(tok, ':')
	if idx <= 0 {
		return "", "", false
	}
	cand := strings.ToLower(tok[:idx])
	switch cand {
	case "name", "path", "remote", "branch", "commit", "author", "note", "group", "tag", "is":
		return cand, tok[idx+1:], true
	case "url":
		return "remote", tok[idx+1:], true
	case "msg", "subject":
		return "commit", tok[idx+1:], true
	case "g":
		return "group", tok[idx+1:], true
	case "t":
		return "tag", tok[idx+1:], true
	}
	return "", "", false
}

// tokenize 按空白分词，支持引号包裹短语；不将反斜杠视为转义以兼容 Windows 路径。
func tokenize(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// NormalizeFieldList 规范化逗号分隔或切片形式的字段列表。
func NormalizeFieldList(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	var out []string
	for _, item := range raw {
		for _, part := range strings.Split(item, ",") {
			f := strings.ToLower(strings.TrimSpace(part))
			if f == "" {
				continue
			}
			switch f {
			case "url":
				f = "remote"
			case "msg", "subject":
				f = "commit"
			case "g":
				f = "group"
			case "t":
				f = "tag"
			}
			if !isKnownField(f) {
				return nil, fmt.Errorf("未知检索字段 %q，可选: %s", part, strings.Join(KnownFields, ", "))
			}
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	return out, nil
}

func isKnownField(f string) bool {
	for _, k := range KnownFields {
		if k == f {
			return true
		}
	}
	return false
}
