package logx

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
)

const mask = "***"

var (
	reUserinfo = regexp.MustCompile(`(?i)([a-z][a-z0-9+.\-]*://[^/\s:@]+):[^@\s/]+@`)
	reAuth     = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=\-]+`)
	reKV       = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|token|password|passwd|secret|(?:pass|rss|auth)[_-]?key|torrent[_-]?pass)(=|"?:\s*)("?)[^&\s"']+`)
	reLink     = regexp.MustCompile(`(?i)(https?://[^/\s"'：，；。、）]+)/[^\s"'：，；。、）]+`)
	reMagnet   = regexp.MustCompile(`(?i)magnet:\?[^\s"'：，；。、）]+`)
)

// Redact 把文本里的密码、token、密钥抹掉：URL 里的账号密码、Bearer/Basic 凭据、
// 形如 token=…、api_key=…、passkey=… 的键值。日志里不允许出现这些。
func Redact(s string) string {
	if s == "" {
		return s
	}
	s = reUserinfo.ReplaceAllString(s, "${1}:"+mask+"@")
	s = reAuth.ReplaceAllString(s, "${1} "+mask)
	s = reKV.ReplaceAllString(s, "${1}${2}${3}"+mask)
	return s
}

// RedactLinks 除了 Redact，还把链接截到只剩域名：种子和 RSS 的地址里常带个人密钥，不一定写成键值。
func RedactLinks(s string) string {
	return reMagnet.ReplaceAllString(reLink.ReplaceAllString(Redact(s), "${1}/…"), "magnet:…")
}

var sensitiveKeys = []string{"password", "passwd", "secret", "token", "apikey", "api_key", "api-key", "authorization", "cookie", "credential", "passkey", "rsskey", "authkey", "torrent_pass"}

func sensitiveKey(k string) bool {
	k = strings.ToLower(k)
	if k == "key" || k == "pass" || k == "pwd" {
		return true
	}
	for _, s := range sensitiveKeys {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

func redactAttr(a slog.Attr) slog.Attr {
	v := a.Value.Resolve()
	if sensitiveKey(a.Key) {
		return slog.String(a.Key, mask)
	}
	switch v.Kind() {
	case slog.KindGroup:
		in := v.Group()
		out := make([]any, 0, len(in))
		for _, g := range in {
			out = append(out, redactAttr(g))
		}
		return slog.Group(a.Key, out...)
	case slog.KindString:
		return slog.String(a.Key, Redact(v.String()))
	case slog.KindAny:
		return slog.String(a.Key, Redact(fmt.Sprint(v.Any())))
	}
	return slog.Attr{Key: a.Key, Value: v}
}

// redactHandler 在日志进入任何输出（终端、文件、网页缓冲）之前统一脱敏。
type redactHandler struct{ next slog.Handler }

func (h redactHandler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

func (h redactHandler) Handle(ctx context.Context, r slog.Record) error {
	out := slog.NewRecord(r.Time, r.Level, Redact(r.Message), r.PC)
	r.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(redactAttr(a))
		return true
	})
	return h.next.Handle(ctx, out)
}

func (h redactHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	red := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		red[i] = redactAttr(a)
	}
	return redactHandler{h.next.WithAttrs(red)}
}

func (h redactHandler) WithGroup(name string) slog.Handler {
	return redactHandler{h.next.WithGroup(name)}
}
