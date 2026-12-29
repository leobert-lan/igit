package gitinfo

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/leobert-lan/igit/internal/util"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// 原生媒体流按类型设定的只读预览体积上限，避免超大媒体导致内存/带宽失控。
const (
	MaxImageRawBytes int64 = 20 * 1024 * 1024
	MaxPDFRawBytes   int64 = 50 * 1024 * 1024
	MaxAudioRawBytes int64 = 100 * 1024 * 1024
	MaxVideoRawBytes int64 = 200 * 1024 * 1024
)

// PreviewKind 定义只读文件预览大类契约，与前端渲染器一一映射：
// - "markdown": GFM 文档（支持预览/源码切换与仓内相对图片）
// - "code":     通用源码或纯文本（支持语法高亮与行号）
// - "json":     JSON 结构化文本（支持格式化树/源码切换）
// - "csv":      CSV/TSV 表格文本（支持表格/源码切换）
// - "svg":      矢量图（安全图片态预览 + XML 源码切换，绝不内联执行脚本）
// - "image":    浏览器原生位图图片
// - "pdf":      浏览器原生 PDF 文档
// - "audio":    浏览器原生音频
// - "video":    浏览器原生视频
// - "binary":   未知或暂不支持在线预览的二进制文件（前端退化为元信息 + 本地定位）
const (
	PreviewKindMarkdown = "markdown"
	PreviewKindCode     = "code"
	PreviewKindJSON     = "json"
	PreviewKindCSV      = "csv"
	PreviewKindSVG      = "svg"
	PreviewKindImage    = "image"
	PreviewKindPDF      = "pdf"
	PreviewKindAudio    = "audio"
	PreviewKindVideo    = "video"
	PreviewKindBinary   = "binary"
)

// RawMediaSpec 描述允许通过 /api/repo/raw 安全流式读取的媒体白名单项。
// 严禁将 text/html、application/javascript 等可执行类型加入白名单。
type RawMediaSpec struct {
	Kind     string
	Mime     string
	MaxBytes int64
}

var safeRawMediaByExt = map[string]RawMediaSpec{
	// 位图图片
	".png":  {Kind: PreviewKindImage, Mime: "image/png", MaxBytes: MaxImageRawBytes},
	".jpg":  {Kind: PreviewKindImage, Mime: "image/jpeg", MaxBytes: MaxImageRawBytes},
	".jpeg": {Kind: PreviewKindImage, Mime: "image/jpeg", MaxBytes: MaxImageRawBytes},
	".gif":  {Kind: PreviewKindImage, Mime: "image/gif", MaxBytes: MaxImageRawBytes},
	".webp": {Kind: PreviewKindImage, Mime: "image/webp", MaxBytes: MaxImageRawBytes},
	".bmp":  {Kind: PreviewKindImage, Mime: "image/bmp", MaxBytes: MaxImageRawBytes},
	".ico":  {Kind: PreviewKindImage, Mime: "image/x-icon", MaxBytes: MaxImageRawBytes},
	".avif": {Kind: PreviewKindImage, Mime: "image/avif", MaxBytes: MaxImageRawBytes},
	// SVG（必须在 HTTP 层叠加 sandbox CSP 且仅以 <img> 消费）
	".svg": {Kind: PreviewKindSVG, Mime: "image/svg+xml", MaxBytes: MaxImageRawBytes},
	// PDF
	".pdf": {Kind: PreviewKindPDF, Mime: "application/pdf", MaxBytes: MaxPDFRawBytes},
	// 音频
	".mp3":  {Kind: PreviewKindAudio, Mime: "audio/mpeg", MaxBytes: MaxAudioRawBytes},
	".wav":  {Kind: PreviewKindAudio, Mime: "audio/wav", MaxBytes: MaxAudioRawBytes},
	".ogg":  {Kind: PreviewKindAudio, Mime: "audio/ogg", MaxBytes: MaxAudioRawBytes},
	".oga":  {Kind: PreviewKindAudio, Mime: "audio/ogg", MaxBytes: MaxAudioRawBytes},
	".opus": {Kind: PreviewKindAudio, Mime: "audio/ogg", MaxBytes: MaxAudioRawBytes},
	".m4a":  {Kind: PreviewKindAudio, Mime: "audio/mp4", MaxBytes: MaxAudioRawBytes},
	".flac": {Kind: PreviewKindAudio, Mime: "audio/flac", MaxBytes: MaxAudioRawBytes},
	".aac":  {Kind: PreviewKindAudio, Mime: "audio/aac", MaxBytes: MaxAudioRawBytes},
	// 视频
	".mp4":  {Kind: PreviewKindVideo, Mime: "video/mp4", MaxBytes: MaxVideoRawBytes},
	".m4v":  {Kind: PreviewKindVideo, Mime: "video/mp4", MaxBytes: MaxVideoRawBytes},
	".webm": {Kind: PreviewKindVideo, Mime: "video/webm", MaxBytes: MaxVideoRawBytes},
	".ogv":  {Kind: PreviewKindVideo, Mime: "video/ogg", MaxBytes: MaxVideoRawBytes},
	".mov":  {Kind: PreviewKindVideo, Mime: "video/quicktime", MaxBytes: MaxVideoRawBytes},
}

// LookupSafeRawMedia 按扩展名查表判断文件是否在安全媒体白名单内。
func LookupSafeRawMedia(relPath string) (RawMediaSpec, bool) {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(relPath)))
	spec, ok := safeRawMediaByExt[ext]
	return spec, ok
}

// hasHiddenGitDirSegment 拦截访问 .git 内部元数据目录（如 .git/config 可能含内嵌凭据），
// 但不误伤 .gitignore / .gitattributes / .github 等正常仓库文件。
func hasHiddenGitDirSegment(relPath string) bool {
	norm := strings.ReplaceAll(strings.TrimSpace(relPath), `\`, "/")
	for _, seg := range strings.Split(norm, "/") {
		if strings.EqualFold(seg, ".git") {
			return true
		}
	}
	return false
}

// ResolveSafeRepoFile 校验并返回仓库内普通文件的绝对真实路径与元信息。
// 同时防路径穿越、绝对路径、符号链接逃逸与 .git 内部文件暴露。
func ResolveSafeRepoFile(repoDir, relPath string) (string, os.FileInfo, error) {
	if hasHiddenGitDirSegment(relPath) {
		return "", nil, errors.New("禁止预览 .git 内部文件")
	}
	full, err := safeJoinUnder(repoDir, relPath)
	if err != nil {
		return "", nil, err
	}
	fi, err := os.Stat(util.LongPath(full))
	if err != nil {
		return "", nil, err
	}
	if fi.IsDir() {
		return "", nil, errors.New("目标是目录而非文件")
	}
	return full, fi, nil
}

// ReadRepoDir 读取仓库指定子目录的直接子项，用于前端文件树按需懒加载深层目录。
func ReadRepoDir(repoDir, relDir string, maxEntries int) ([]FileNode, bool, error) {
	if maxEntries <= 0 {
		maxEntries = 300
	}
	cleanRel := strings.Trim(strings.ReplaceAll(strings.TrimSpace(relDir), `\`, "/"), "/")
	targetDir := repoDir
	depth := 0
	if cleanRel != "" {
		if hasHiddenGitDirSegment(cleanRel) {
			return nil, false, errors.New("禁止浏览 .git 目录")
		}
		full, err := safeJoinUnder(repoDir, cleanRel)
		if err != nil {
			return nil, false, err
		}
		fi, err := os.Stat(util.LongPath(full))
		if err != nil {
			return nil, false, err
		}
		if !fi.IsDir() {
			return nil, false, errors.New("目标不是目录")
		}
		targetDir = full
		depth = strings.Count(cleanRel, "/") + 1
	}

	entries, err := os.ReadDir(util.LongPath(targetDir))
	if err != nil {
		return nil, false, err
	}
	sortDirEntries(entries)

	nodes := make([]FileNode, 0, len(entries))
	truncated := false
	for _, e := range entries {
		if len(nodes) >= maxEntries {
			truncated = true
			break
		}
		name := e.Name()
		if e.Type()&os.ModeSymlink != 0 {
			continue
		}
		if e.IsDir() && treeSkipDirs[strings.ToLower(name)] {
			continue
		}
		rel := name
		if cleanRel != "" {
			rel = cleanRel + "/" + name
		}
		node := FileNode{
			Path:  rel,
			Name:  name,
			IsDir: e.IsDir(),
			Depth: depth,
		}
		if e.IsDir() {
			node.HasMore = true
		} else if fi, err := e.Info(); err == nil {
			node.Size = fi.Size()
		}
		nodes = append(nodes, node)
	}
	return nodes, truncated, nil
}

func sortDirEntries(entries []os.DirEntry) {
	sort.Slice(entries, func(i, j int) bool {
		di, dj := entries[i].IsDir(), entries[j].IsDir()
		if di != dj {
			return di
		}
		ni, nj := strings.ToLower(entries[i].Name()), strings.ToLower(entries[j].Name())
		ri, rj := strings.HasPrefix(ni, "readme"), strings.HasPrefix(nj, "readme")
		if ri != rj {
			return ri
		}
		return ni < nj
	})
}

// ReadFilePreview 安全读取仓库内单个文件的只读预览元信息及文本内容。
// - 媒体白名单文件（图片/PDF/音视频）只返回元信息与 RawSupported 标记，不经 JSON 搬运二进制内容；
// - SVG 兼具安全图片态与 XML 源码态，同时提供 RawSupported 与受限文本内容；
// - 文本类文件自动识别 UTF-8、UTF-16 BOM 与 GB18030/GBK，并修剪截断处残留的不完整多字节尾序列。
func ReadFilePreview(dir, relPath string) (*FilePreview, error) {
	full, fi, err := ResolveSafeRepoFile(dir, relPath)
	if err != nil {
		return nil, err
	}
	normPath := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(relPath)), "./")

	if spec, ok := LookupSafeRawMedia(normPath); ok {
		withinLimit := fi.Size() <= spec.MaxBytes
		if spec.Kind == PreviewKindSVG {
			txt, terr := readLimitedText(full, maxPreviewBytes)
			if terr != nil {
				return nil, terr
			}
			txt.Path = normPath
			txt.Kind = PreviewKindSVG
			txt.Mime = spec.Mime
			txt.Language = "xml"
			txt.Size = fi.Size()
			txt.MaxRawBytes = spec.MaxBytes
			txt.RawSupported = withinLimit
			txt.RawTooLarge = !withinLimit
			txt.IsMarkdown = false
			return txt, nil
		}
		return &FilePreview{
			Path:         normPath,
			Kind:         spec.Kind,
			Mime:         spec.Mime,
			Size:         fi.Size(),
			MaxRawBytes:  spec.MaxBytes,
			RawSupported: withinLimit,
			RawTooLarge:  !withinLimit,
			IsBinary:     true,
		}, nil
	}

	prev, err := readLimitedText(full, maxPreviewBytes)
	if err != nil {
		return nil, err
	}
	prev.Path = normPath
	prev.Size = fi.Size()
	if prev.IsBinary {
		prev.Kind = PreviewKindBinary
		prev.Mime = fallbackBinaryLabel(normPath)
		return prev, nil
	}
	kind, lang := classifyTextFile(normPath)
	prev.Kind = kind
	prev.Language = lang
	prev.IsMarkdown = kind == PreviewKindMarkdown
	return prev, nil
}

func readLimitedText(fullPath string, limit int64) (*FilePreview, error) {
	f, err := os.Open(util.LongPath(fullPath))
	if err != nil {
		return nil, err
	}
	defer f.Close()

	buf, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	truncated := int64(len(buf)) > limit
	if truncated {
		buf = buf[:limit]
	}
	content, encoding, isBinary := decodeTextBytes(buf, truncated)
	if isBinary {
		return &FilePreview{
			Kind:      PreviewKindBinary,
			IsBinary:  true,
			Truncated: truncated,
		}, nil
	}
	return &FilePreview{
		Content:   content,
		Encoding:  encoding,
		Truncated: truncated,
	}, nil
}

// decodeTextBytes 将有限字节切片解码为 UTF-8 字符串，兼容 UTF-8、UTF-16 BOM 与 GB18030/GBK。
func decodeTextBytes(buf []byte, truncated bool) (content string, encoding string, isBinary bool) {
	if len(buf) == 0 {
		return "", "", false
	}
	// 1. UTF-8 BOM
	if bytes.HasPrefix(buf, []byte{0xEF, 0xBB, 0xBF}) {
		body := buf[3:]
		if truncated {
			body = trimIncompleteUTF8Tail(body)
		}
		if bytes.IndexByte(body, 0) < 0 && utf8.Valid(body) {
			return string(body), "", false
		}
	}
	// 2. UTF-16 LE / BE BOM
	if len(buf) >= 2 && ((buf[0] == 0xFF && buf[1] == 0xFE) || (buf[0] == 0xFE && buf[1] == 0xFF)) {
		isLE := buf[0] == 0xFF
		body := buf
		if truncated && len(body)%2 == 1 {
			body = body[:len(body)-1]
		}
		endian := unicode.BigEndian
		encName := "UTF-16BE"
		if isLE {
			endian = unicode.LittleEndian
			encName = "UTF-16LE"
		}
		dec := unicode.UTF16(endian, unicode.UseBOM).NewDecoder()
		out, _, err := transform.Bytes(dec, body)
		if err == nil && isLikelyText(out) {
			return string(out), encName, false
		}
	}
	// 3. 存在 NUL 字节且非 UTF-16 BOM，视为二进制
	if bytes.IndexByte(buf, 0) >= 0 {
		return "", "", true
	}
	// 4. 原生 UTF-8（截断时先修剪尾部最多 3 字节不完整码点，防止大中文文件被误判为二进制）
	candidate := buf
	if truncated {
		candidate = trimIncompleteUTF8Tail(candidate)
	}
	if utf8.Valid(candidate) {
		return string(candidate), "", false
	}
	// 5. GB18030（兼容 GBK / GB2312），Windows 中文工程常见历史编码
	if decoded, ok := tryDecodeGB18030(buf, truncated); ok {
		return decoded, "GB18030", false
	}
	return "", "", true
}

func trimIncompleteUTF8Tail(b []byte) []byte {
	// 最多回退 3 字节，丢弃截断边界处的残缺 UTF-8 多字节序列
	for cut := 0; cut <= 3 && cut < len(b); cut++ {
		sub := b[:len(b)-cut]
		if utf8.Valid(sub) {
			return sub
		}
	}
	return b
}

func tryDecodeGB18030(buf []byte, truncated bool) (string, bool) {
	maxTrim := 0
	if truncated {
		maxTrim = 3
	}
	for cut := 0; cut <= maxTrim && cut < len(buf); cut++ {
		sub := buf[:len(buf)-cut]
		dec := simplifiedchinese.GB18030.NewDecoder()
		out, _, err := transform.Bytes(dec, sub)
		if err != nil {
			continue
		}
		if !utf8.Valid(out) || bytes.ContainsRune(out, utf8.RuneError) {
			continue
		}
		if isLikelyText(out) {
			return string(out), true
		}
	}
	return "", false
}

// isLikelyText 通过不可见控制字符比例过滤无 NUL 字节的随机二进制数据。
func isLikelyText(utf8Bytes []byte) bool {
	if len(utf8Bytes) == 0 {
		return true
	}
	ctrl := 0
	total := 0
	for len(utf8Bytes) > 0 {
		r, sz := utf8.DecodeRune(utf8Bytes)
		utf8Bytes = utf8Bytes[sz:]
		total++
		if r == 0 {
			return false
		}
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' && r != '\f' && r != '\v' && r != 0x1b {
			ctrl++
		}
	}
	return total == 0 || ctrl*100 <= total
}

func classifyTextFile(relPath string) (kind string, lang string) {
	low := strings.ToLower(relPath)
	ext := filepath.Ext(low)
	switch ext {
	case ".md", ".markdown", ".mdx":
		return PreviewKindMarkdown, "markdown"
	case ".json":
		return PreviewKindJSON, "json"
	case ".csv":
		return PreviewKindCSV, "csv"
	case ".tsv":
		return PreviewKindCSV, "tsv"
	default:
		return PreviewKindCode, DetectCodeLanguage(relPath)
	}
}

// DetectCodeLanguage 根据文件名与扩展名推断轻量语法高亮语言标识。
func DetectCodeLanguage(relPath string) string {
	base := strings.ToLower(filepath.Base(relPath))
	switch base {
	case "dockerfile":
		return "dockerfile"
	case "makefile", "gnumakefile":
		return "makefile"
	case "cmakelists.txt":
		return "cmake"
	case "go.mod", "go.sum":
		return "go"
	case ".gitignore", ".gitattributes", ".dockerignore", ".editorconfig", ".env":
		return "ini"
	}
	if strings.HasPrefix(base, "dockerfile.") {
		return "dockerfile"
	}
	if strings.HasPrefix(base, ".env.") {
		return "ini"
	}

	ext := strings.ToLower(filepath.Ext(base))
	switch ext {
	case ".go":
		return "go"
	case ".js", ".mjs", ".cjs", ".jsx":
		return "javascript"
	case ".ts", ".mts", ".cts", ".tsx":
		return "typescript"
	case ".json", ".jsonc":
		return "json"
	case ".py", ".pyw", ".pyi":
		return "python"
	case ".rs":
		return "rust"
	case ".c", ".h":
		return "c"
	case ".cc", ".cpp", ".cxx", ".hpp", ".hh", ".hxx":
		return "cpp"
	case ".java":
		return "java"
	case ".kt", ".kts":
		return "kotlin"
	case ".cs":
		return "csharp"
	case ".rb":
		return "ruby"
	case ".php":
		return "php"
	case ".swift":
		return "swift"
	case ".sh", ".bash", ".zsh", ".fish":
		return "shell"
	case ".ps1", ".psm1", ".psd1":
		return "powershell"
	case ".bat", ".cmd":
		return "batch"
	case ".sql":
		return "sql"
	case ".html", ".htm", ".xhtml", ".vue", ".svelte":
		return "html"
	case ".xml", ".xsl", ".xsd", ".plist", ".csproj", ".ui", ".qrc", ".qml":
		return "xml"
	case ".css", ".scss", ".sass", ".less":
		return "css"
	case ".yaml", ".yml":
		return "yaml"
	case ".toml":
		return "toml"
	case ".ini", ".cfg", ".conf", ".properties":
		return "ini"
	case ".diff", ".patch":
		return "diff"
	case ".proto":
		return "proto"
	case ".lua":
		return "lua"
	case ".dart":
		return "dart"
	case ".groovy", ".gradle":
		return "groovy"
	case ".md", ".markdown", ".mdx":
		return "markdown"
	case ".csv":
		return "csv"
	case ".tsv":
		return "tsv"
	default:
		return "text"
	}
}

func fallbackBinaryLabel(relPath string) string {
	ext := strings.ToLower(filepath.Ext(relPath))
	if ext == "" {
		return "application/octet-stream"
	}
	return fmt.Sprintf("application/octet-stream (%s)", strings.TrimPrefix(ext, "."))
}
