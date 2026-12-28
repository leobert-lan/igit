package search

import (
	"sort"
	"strings"

	"github.com/leobert-lan/igit/internal/state"
)

// Options 控制元数据检索行为。
type Options struct {
	Regex   bool            // -E 强制正则
	Invert  bool            // -v 反向选择未命中的仓库
	Fields  []string        // 仅在指定字段内匹配未带前缀的自由词
	DupeIDs map[string]bool // 预计算的重复克隆仓库 ID 集合
}

// FieldMatch 描述单个字段的命中证据与切片，便于终端和 Web 端直接高亮而无需计算字节偏移。
type FieldMatch struct {
	Field   string `json:"field"`
	Text    string `json:"text"`
	Before  string `json:"before"`
	Matched string `json:"matched"`
	After   string `json:"after"`
}

// Hit 描述一条命中的仓库及其命中证据。
type Hit struct {
	Repo    *state.Repo  `json:"repo"`
	Matches []FieldMatch `json:"matches,omitempty"`
}

// Execute 解析表达式并在候选仓库切片中执行跨字段元数据检索。
func Execute(repos []*state.Repo, rawQuery string, opts Options) ([]Hit, error) {
	q, err := Parse(rawQuery, opts.Regex)
	if err != nil {
		return nil, err
	}
	fields, err := NormalizeFieldList(opts.Fields)
	if err != nil {
		return nil, err
	}
	if len(fields) == 0 {
		fields = KnownFields
	}

	dupes := opts.DupeIDs
	if dupes == nil && q.NeedsDupes() {
		dupes = ComputeDupeIDSet(repos)
	}

	out := make([]Hit, 0, len(repos))
	for _, r := range repos {
		if r == nil {
			continue
		}
		ok, matches := evalRepo(r, q, fields, dupes)
		if opts.Invert {
			if !ok {
				out = append(out, Hit{Repo: r})
			}
			continue
		}
		if ok {
			out = append(out, Hit{Repo: r, Matches: matches})
		}
	}
	return out, nil
}

func evalRepo(r *state.Repo, q *Query, defaultFields []string, dupes map[string]bool) (bool, []FieldMatch) {
	if q == nil || len(q.Clauses) == 0 {
		return true, nil
	}
	var matches []FieldMatch
	seenMatch := map[string]bool{}

	for _, cl := range q.Clauses {
		ok, fm := evalClause(r, cl, defaultFields, dupes)
		if cl.Neg {
			if ok {
				return false, nil
			}
			continue
		}
		if !ok {
			return false, nil
		}
		if fm != nil {
			key := fm.Field + "\x00" + fm.Text + "\x00" + fm.Matched
			if !seenMatch[key] {
				seenMatch[key] = true
				matches = append(matches, *fm)
			}
		}
	}
	return true, matches
}

func evalClause(r *state.Repo, cl Clause, defaultFields []string, dupes map[string]bool) (bool, *FieldMatch) {
	if cl.Field == "is" {
		return evalPredicate(r, cl.Value, dupes), nil
	}
	fields := defaultFields
	if cl.Field != "" {
		fields = []string{cl.Field}
	}
	for _, f := range fields {
		vals := repoFieldValues(r, f)
		for _, text := range vals {
			if fm, ok := matchText(f, text, cl); ok {
				return true, &fm
			}
		}
	}
	return false, nil
}

func evalPredicate(r *state.Repo, pred string, dupes map[string]bool) bool {
	switch pred {
	case "dirty":
		return r.Dirty
	case "clean":
		return !r.Dirty
	case "unpushed", "ahead":
		return r.Ahead > 0
	case "behind":
		return r.Behind > 0
	case "ungrouped", "orphan":
		return strings.TrimSpace(r.Group) == ""
	case "grouped":
		return strings.TrimSpace(r.Group) != ""
	case "no-remote", "noremote":
		return r.PrimaryURL == "" && len(r.Remotes) == 0
	case "no-upstream", "noupstream":
		return !r.HasUpstream
	case "missing":
		return r.Missing
	case "ignored":
		return r.Ignored
	case "dupe", "dupes", "duplicate":
		return dupes != nil && dupes[r.ID]
	case "untagged":
		return len(r.Tags) == 0
	case "tagged":
		return len(r.Tags) > 0
	default:
		return false
	}
}

func repoFieldValues(r *state.Repo, field string) []string {
	switch field {
	case "name":
		if r.Name != "" {
			return []string{r.Name}
		}
	case "path":
		if r.Path != "" {
			return []string{r.Path}
		}
	case "remote":
		seen := map[string]bool{}
		var urls []string
		if r.PrimaryURL != "" {
			seen[r.PrimaryURL] = true
			urls = append(urls, r.PrimaryURL)
		}
		if len(r.Remotes) > 0 {
			keys := make([]string, 0, len(r.Remotes))
			for k := range r.Remotes {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				u := strings.TrimSpace(r.Remotes[k])
				if u != "" && !seen[u] {
					seen[u] = true
					urls = append(urls, u)
				}
			}
		}
		return urls
	case "branch":
		if r.Branch != "" {
			return []string{r.Branch}
		}
		if r.Detached {
			return []string{"detached"}
		}
	case "commit":
		short := r.Commit
		if len(short) > 7 {
			short = short[:7]
		}
		combined := strings.TrimSpace(short + " " + r.Subject)
		if combined != "" {
			return []string{combined}
		}
	case "author":
		if r.Author != "" {
			return []string{r.Author}
		}
	case "note":
		if r.Note != "" {
			return []string{r.Note}
		}
	case "group":
		if r.Group != "" {
			return []string{r.Group}
		}
	case "tag":
		if len(r.Tags) > 0 {
			return r.Tags
		}
	}
	return nil
}

func matchText(field, text string, cl Clause) (FieldMatch, bool) {
	if text == "" || cl.Value == "" {
		return FieldMatch{}, false
	}
	if cl.Re != nil {
		loc := cl.Re.FindStringIndex(text)
		if loc == nil {
			return FieldMatch{}, false
		}
		return FieldMatch{
			Field:   field,
			Text:    text,
			Before:  text[:loc[0]],
			Matched: text[loc[0]:loc[1]],
			After:   text[loc[1]:],
		}, true
	}

	// 大小写不敏感匹配：按 rune 比对，避免某些 Unicode 字符 ToLower 后字节长度变化导致切片越界。
	tr := []rune(text)
	qr := []rune(strings.ToLower(cl.Value))
	if len(qr) == 0 || len(qr) > len(tr) {
		return FieldMatch{}, false
	}
	lowerTr := make([]rune, len(tr))
	for i, ch := range tr {
		lr := []rune(strings.ToLower(string(ch)))
		if len(lr) > 0 {
			lowerTr[i] = lr[0]
		} else {
			lowerTr[i] = ch
		}
	}
	for i := 0; i <= len(lowerTr)-len(qr); i++ {
		matched := true
		for j := 0; j < len(qr); j++ {
			if lowerTr[i+j] != qr[j] {
				matched = false
				break
			}
		}
		if matched {
			return FieldMatch{
				Field:   field,
				Text:    text,
				Before:  string(tr[:i]),
				Matched: string(tr[i : i+len(qr)]),
				After:   string(tr[i+len(qr):]),
			}, true
		}
	}
	return FieldMatch{}, false
}

// NormalizeRemoteKey 归一化远端 URL，用于识别同源重复克隆（去除 HTTPS 用户名与 .git 后缀）。
func NormalizeRemoteKey(raw string) string {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return ""
	}
	for _, scheme := range []string{"https://", "http://"} {
		if strings.HasPrefix(s, scheme) {
			rest := strings.TrimPrefix(s, scheme)
			if at := strings.IndexByte(rest, '@'); at >= 0 {
				slash := strings.IndexByte(rest, '/')
				if slash < 0 || at < slash {
					rest = rest[at+1:]
				}
			}
			s = scheme + rest
			break
		}
	}
	s = strings.TrimSuffix(s, "/")
	s = strings.TrimSuffix(s, ".git")
	return s
}

// ComputeDupeMap 返回每个存在同源副本的仓库 ID 对应的其它副本列表。
func ComputeDupeMap(repos []*state.Repo) map[string][]*state.Repo {
	buckets := map[string][]*state.Repo{}
	for _, r := range repos {
		if r == nil {
			continue
		}
		key := NormalizeRemoteKey(r.PrimaryURL)
		if key == "" {
			continue
		}
		buckets[key] = append(buckets[key], r)
	}
	out := map[string][]*state.Repo{}
	for _, group := range buckets {
		if len(group) < 2 {
			continue
		}
		for _, r := range group {
			others := make([]*state.Repo, 0, len(group)-1)
			for _, o := range group {
				if o.ID != r.ID {
					others = append(others, o)
				}
			}
			out[r.ID] = others
		}
	}
	return out
}

// ComputeDupeIDSet 返回所有存在同源重复副本的仓库 ID 集合。
func ComputeDupeIDSet(repos []*state.Repo) map[string]bool {
	m := ComputeDupeMap(repos)
	set := make(map[string]bool, len(m))
	for id := range m {
		set[id] = true
	}
	return set
}
