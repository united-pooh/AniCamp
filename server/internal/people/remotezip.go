package people

import (
	"archive/zip"
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/united-pooh/anicamp/server/internal/netx"
)

const (
	userAgent = "AniCamp/0.3 (self-hosted anime hub)"
	// 这么久一个字节都没收到就当断线，重新连
	idleLimit = 60 * time.Second
	// 连续这么多次重连都没下到东西才放弃
	maxStalls = 5
	// 往后跳这么近时直接读掉，比重新连一次快
	skipAhead = 64 << 10
)

// remoteFile 把远端文件当成本地文件读：顺着读时只用一条连接，断了从断点接着下。
// 数据包里有一半内容用不到，这样可以只下需要的那几个文件。
type remoteFile struct {
	ctx    context.Context
	hub    *netx.Hub
	url    string
	size   int64
	wait   time.Duration
	onRead func(n int)

	body  *bufio.Reader
	close func()
	pos   int64
}

func openRemoteZip(ctx context.Context, hub *netx.Hub, url string, size int64, wait time.Duration, onRead func(int)) (*zip.Reader, *remoteFile, error) {
	f := &remoteFile{ctx: ctx, hub: hub, url: url, size: size, wait: wait, onRead: onRead}
	zr, err := zip.NewReader(f, size)
	if err != nil {
		f.drop()
		return nil, nil, fmt.Errorf("打开数据包：%w", err)
	}
	return zr, f, nil
}

// refusedError 是重试也没用的回应。
type refusedError struct{ msg string }

func (e *refusedError) Error() string { return e.msg }

func (f *remoteFile) ReadAt(p []byte, off int64) (n int, err error) {
	if off >= f.size {
		return 0, io.EOF
	}
	var end error
	if rest := f.size - off; int64(len(p)) > rest {
		p, end = p[:rest], io.EOF
	}
	stalls := 0
	for n < len(p) {
		m := 0
		if err = f.seek(off + int64(n)); err == nil {
			m, err = f.body.Read(p[n:])
			n += m
			f.pos += int64(m)
		}
		if m > 0 {
			stalls = 0
			f.onRead(m)
		}
		if err == nil {
			continue
		}
		f.drop()
		if f.ctx.Err() != nil {
			return n, f.ctx.Err()
		}
		if refused := (*refusedError)(nil); errors.As(err, &refused) {
			return n, err
		}
		if m == 0 {
			stalls++
		}
		if stalls >= maxStalls {
			if errors.Is(err, context.Canceled) {
				err = fmt.Errorf("%.0f 秒没有收到数据", idleLimit.Seconds())
			}
			return n, fmt.Errorf("下载中断：%w", err)
		}
		select {
		case <-f.ctx.Done():
			return n, f.ctx.Err()
		case <-time.After(f.wait * time.Duration(stalls)):
		}
	}
	return n, end
}

func (f *remoteFile) seek(off int64) error {
	if f.body != nil && off >= f.pos && off-f.pos <= skipAhead {
		n, err := f.body.Discard(int(off - f.pos))
		f.pos += int64(n)
		return err
	}
	f.drop()
	ctx, cancel := context.WithCancel(f.ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url, nil)
	if err != nil {
		cancel()
		return &refusedError{err.Error()}
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-", off))
	resp, err := f.hub.DoLong(req)
	if err != nil {
		cancel()
		return err
	}
	fail := func(err error) error {
		resp.Body.Close()
		cancel()
		return err
	}
	switch {
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
		return fail(fmt.Errorf("HTTP %d", resp.StatusCode))
	case resp.StatusCode == http.StatusOK:
		return fail(&refusedError{"下载地址不支持断点续传，可能被代理改写了"})
	case resp.StatusCode != http.StatusPartialContent:
		return fail(&refusedError{fmt.Sprintf("HTTP %d", resp.StatusCode)})
	}
	if want := fmt.Sprintf("bytes %d-%d/%d", off, f.size-1, f.size); resp.Header.Get("Content-Range") != want {
		return fail(&refusedError{fmt.Sprintf("数据包大小对不上：%s", resp.Header.Get("Content-Range"))})
	}
	watch := time.AfterFunc(idleLimit, cancel)
	f.body = bufio.NewReaderSize(&watchedReader{resp.Body, watch}, 256<<10)
	f.pos = off
	f.close = func() {
		watch.Stop()
		resp.Body.Close()
		cancel()
	}
	return nil
}

func (f *remoteFile) drop() {
	if f.close != nil {
		f.close()
	}
	f.body, f.close = nil, nil
}

type watchedReader struct {
	r     io.Reader
	watch *time.Timer
}

func (w *watchedReader) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if n > 0 {
		w.watch.Reset(idleLimit)
	}
	return n, err
}
