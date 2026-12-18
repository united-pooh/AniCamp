package meta

import "testing"

func TestPlainText(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"  普通简介  ", "普通简介"},
		{"第一段<br><br>第二段", "第一段\n\n第二段"},
		{"第一段<br />\n\n\n第二段", "第一段\n\n第二段"},
		{"<i>Note:</i> 早期上映", "Note: 早期上映"},
		{"A &amp; B &lt;3", "A & B <3"},
		{"a < b 且 c > d", "a < b 且 c > d"},
		{"行内   多个空格", "行内 多个空格"},
	}
	for _, c := range cases {
		if got := PlainText(c.in); got != c.want {
			t.Errorf("PlainText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
