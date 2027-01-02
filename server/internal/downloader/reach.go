package downloader

import (
	"errors"
	"net"
	"net/url"
	"syscall"
)

// ErrLogin 是用户名或密码被拒，不是网络不通。
var ErrLogin = errors.New("qBittorrent 登录失败")

// Unreachable 表示整个下载器都问不到（连不上、登录不了），换一个任务去问也一样。
func Unreachable(err error) bool {
	var u *url.Error
	return errors.As(err, &u) || errors.Is(err, ErrLogin)
}

// Reason 是给人看的原因：去掉地址和每次都变的本地端口。
func Reason(err error) string {
	var dns *net.DNSError
	var u *url.Error
	var op *net.OpError
	switch {
	case errors.As(err, &dns):
		return "找不到主机 " + dns.Name
	case errors.Is(err, syscall.ECONNREFUSED):
		return "连接被拒绝"
	case errors.As(err, &u) && u.Timeout():
		return "超时没有回应"
	case errors.As(err, &op):
		return op.Err.Error()
	case u != nil:
		return u.Err.Error()
	}
	return err.Error()
}
