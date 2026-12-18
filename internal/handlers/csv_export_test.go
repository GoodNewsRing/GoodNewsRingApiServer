package handlers

import "testing"

// TestCSVQuote 用户可控文本（单位里可能有逗号/引号/换行）必须正确转义，
// 否则导出的 CSV 会被表格工具解析成错误的列。
func TestCSVQuote(t *testing.T) {
	cases := []struct{ in, want string }{
		{"个", "个"},
		{"a,b", `"a,b"`},
		{`say "hi"`, `"say ""hi"""`},
		{"line\nbreak", "line\nbreak"}, // 单独换行也需要引号
	}
	// 第三个含换行，期望被引号包裹
	cases[3].want = "\"" + "line\nbreak" + "\""
	for _, c := range cases {
		if got := csvQuote(c.in); got != c.want {
			t.Errorf("csvQuote(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestFormatCSVNumber 数值列不能带千分位，否则表格工具会当成文本。
func TestFormatCSVNumber(t *testing.T) {
	if got := formatCSVNumber(1234567); got != "1234567" {
		t.Fatalf("got %q", got)
	}
	if got := formatCSVNumber(12.25); got != "12.25" {
		t.Fatalf("got %q", got)
	}
}
