package gitinfo

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

func TestReadFilePreviewKindsEncodingsAndTruncation(t *testing.T) {
	dir := t.TempDir()

	// 1. Markdown / JSON / CSV / TSV / Code / SVG / Media / Binary
	mustWrite := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("README.md", []byte("# 标题\n\n![图](docs/arch.png)\n"))
	mustWrite("data/config.json", []byte(`{"name":"igit","ok":true}`))
	mustWrite("data/table.csv", []byte("name,count\nalpha,1\n"))
	mustWrite("data/table.tsv", []byte("name\tcount\nalpha\t1\n"))
	mustWrite("Dockerfile", []byte("FROM golang:1.24\n"))
	mustWrite(".gitignore", []byte("*.tmp\n"))
	mustWrite(".github/workflows/ci.yml", []byte("name: ci\n"))
	mustWrite(".git/config", []byte("[core]\n\trepositoryformatversion = 0\n"))
	mustWrite("docs/logo.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"></svg>`))
	mustWrite("docs/arch.png", []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0})
	mustWrite("docs/spec.pdf", []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n"))
	mustWrite("media/demo.mp4", []byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'})
	mustWrite("media/clip.mp3", []byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, 0})
	mustWrite("bin/app.bin", []byte{0x00, 0x01, 0x02, 0xff, 0xfe, 0x00})

	// GB18030 中文文件
	gbkBytes, _, err := transform.Bytes(simplifiedchinese.GB18030.NewEncoder(), []byte("中文GBK说明文档\n第二行"))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite("legacy/gbk.txt", gbkBytes)

	// UTF-16LE BOM 文件
	utf16Bytes, _, err := transform.Bytes(unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder(), []byte("UTF16中文内容\n"))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite("legacy/utf16.txt", utf16Bytes)

	// 超出 256KB 且截断点正好落在中文多字节字符中间的 UTF-8 文件
	chunk := bytes.Repeat([]byte("汉"), (maxPreviewBytes/3)+100)
	// 前置 1 字节 ASCII 让 256KB 边界落在 3 字节中文字符中间
	mustWrite("docs/large_zh.txt", append([]byte("a"), chunk...))

	// 验证分类
	cases := []struct {
		rel      string
		wantKind string
		wantLang string
		wantRaw  bool
		wantBin  bool
	}{
		{"README.md", PreviewKindMarkdown, "markdown", false, false},
		{"data/config.json", PreviewKindJSON, "json", false, false},
		{"data/table.csv", PreviewKindCSV, "csv", false, false},
		{"data/table.tsv", PreviewKindCSV, "tsv", false, false},
		{"Dockerfile", PreviewKindCode, "dockerfile", false, false},
		{".gitignore", PreviewKindCode, "ini", false, false},
		{".github/workflows/ci.yml", PreviewKindCode, "yaml", false, false},
		{"docs/logo.svg", PreviewKindSVG, "xml", true, false},
		{"docs/arch.png", PreviewKindImage, "", true, true},
		{"docs/spec.pdf", PreviewKindPDF, "", true, true},
		{"media/demo.mp4", PreviewKindVideo, "", true, true},
		{"media/clip.mp3", PreviewKindAudio, "", true, true},
		{"bin/app.bin", PreviewKindBinary, "", false, true},
	}
	for _, tc := range cases {
		p, err := ReadFilePreview(dir, tc.rel)
		if err != nil {
			t.Fatalf("ReadFilePreview(%s) error: %v", tc.rel, err)
		}
		if p.Kind != tc.wantKind || p.Language != tc.wantLang || p.RawSupported != tc.wantRaw || p.IsBinary != tc.wantBin {
			t.Fatalf("ReadFilePreview(%s) got kind=%q lang=%q raw=%v bin=%v; want kind=%q lang=%q raw=%v bin=%v",
				tc.rel, p.Kind, p.Language, p.RawSupported, p.IsBinary, tc.wantKind, tc.wantLang, tc.wantRaw, tc.wantBin)
		}
	}

	// SVG 同时保留源码内容
	svgPrev, err := ReadFilePreview(dir, "docs/logo.svg")
	if err != nil || !strings.Contains(svgPrev.Content, "<svg") {
		t.Fatalf("svg should include xml source: %+v err=%v", svgPrev, err)
	}

	// GB18030 解码验证
	gbkPrev, err := ReadFilePreview(dir, "legacy/gbk.txt")
	if err != nil || gbkPrev.IsBinary || gbkPrev.Encoding != "GB18030" || !strings.Contains(gbkPrev.Content, "中文GBK说明文档") {
		t.Fatalf("gb18030 preview failed: %+v err=%v", gbkPrev, err)
	}

	// UTF-16LE 解码验证
	u16Prev, err := ReadFilePreview(dir, "legacy/utf16.txt")
	if err != nil || u16Prev.IsBinary || u16Prev.Encoding != "UTF-16LE" || !strings.Contains(u16Prev.Content, "UTF16中文内容") {
		t.Fatalf("utf16 preview failed: %+v err=%v", u16Prev, err)
	}

	// 大中文 UTF-8 截断不误判二进制
	bigPrev, err := ReadFilePreview(dir, "docs/large_zh.txt")
	if err != nil || bigPrev.IsBinary || !bigPrev.Truncated || !strings.HasPrefix(bigPrev.Content, "a汉") {
		t.Fatalf("truncated utf8 zh misclassified: bin=%v trunc=%v err=%v", bigPrev.IsBinary, bigPrev.Truncated, err)
	}

	// 禁止访问 .git 内部文件
	if _, err := ReadFilePreview(dir, ".git/config"); err == nil {
		t.Fatalf("expected error reading .git/config")
	}
}

func TestReadRepoTreeHasMoreAndReadRepoDirLazyLoad(t *testing.T) {
	dir := t.TempDir()
	deepFile := filepath.Join(dir, "a", "b", "c", "d", "deep.png")
	if err := os.MkdirAll(filepath.Dir(deepFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deepFile, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	nodes, _, _, err := ReadRepoTree(dir, 3, 100)
	if err != nil {
		t.Fatal(err)
	}
	foundC := false
	for _, n := range nodes {
		if n.Path == "a/b/c" {
			foundC = true
			if !n.IsDir || !n.HasMore {
				t.Fatalf("expected a/b/c to be dir with HasMore=true, got %+v", n)
			}
		}
		if n.Path == "a/b/c/d" {
			t.Fatalf("did not expect depth-3 node in initial maxDepth=3 tree")
		}
	}
	if !foundC {
		t.Fatalf("expected a/b/c in initial tree, got %+v", nodes)
	}

	childC, _, err := ReadRepoDir(dir, "a/b/c", 100)
	if err != nil || len(childC) != 1 || childC[0].Path != "a/b/c/d" || !childC[0].HasMore {
		t.Fatalf("ReadRepoDir(a/b/c) unexpected: %+v err=%v", childC, err)
	}
	childD, _, err := ReadRepoDir(dir, "a/b/c/d", 100)
	if err != nil || len(childD) != 1 || childD[0].Path != "a/b/c/d/deep.png" {
		t.Fatalf("ReadRepoDir(a/b/c/d) unexpected: %+v err=%v", childD, err)
	}

	if _, _, err := ReadRepoDir(dir, ".git", 100); err == nil {
		t.Fatalf("expected error listing .git dir")
	}
	if _, _, err := ReadRepoDir(dir, "../", 100); err == nil {
		t.Fatalf("expected error on traversal dir")
	}
}
