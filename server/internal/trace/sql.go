package trace

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"runtime"
	"strings"
)

// SQLDriver 包一层数据库驱动，给每条语句记一个步骤，名字取调用它的存储层方法。返回新驱动的名字。
func SQLDriver(name string) (string, error) {
	db, err := sql.Open(name, "")
	if err != nil {
		return "", err
	}
	defer db.Close()
	sql.Register(name+"-trace", sqlDriver{db.Driver()})
	return name + "-trace", nil
}

type sqlDriver struct{ driver.Driver }

func (d sqlDriver) Open(dsn string) (driver.Conn, error) {
	c, err := d.Driver.Open(dsn)
	if err != nil {
		return nil, err
	}
	return &sqlConn{c}, nil
}

type sqlConn struct{ driver.Conn }

func (c *sqlConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	in, ok := c.Conn.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	_, s := Start(ctx, "db "+storeMethod())
	rows, err := in.QueryContext(ctx, q, args)
	if err != nil {
		s.Finish()
		return nil, err
	}
	return &sqlRows{rows, s}, nil
}

func (c *sqlConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	in, ok := c.Conn.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	_, s := Start(ctx, "db "+storeMethod(), "write", true)
	defer s.Finish()
	return in.ExecContext(ctx, q, args)
}

func (c *sqlConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	in, ok := c.Conn.(driver.ConnBeginTx)
	if !ok {
		return nil, errors.New("驱动不支持事务")
	}
	tx, err := in.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return sqlTx{tx}, nil
}

type sqlTx struct{ driver.Tx }

func (t sqlTx) Commit() error {
	_, s := Start(context.Background(), "db 提交事务", "write", true)
	defer s.Finish()
	return t.Tx.Commit()
}

// sqlRows 读完（关闭）才算这条查询结束：SQLite 是边读边算的。
type sqlRows struct {
	driver.Rows
	span *Span
}

func (r *sqlRows) Close() error {
	defer r.span.Finish()
	return r.Rows.Close()
}

func storeMethod() string {
	if !enabled.Load() {
		return ""
	}
	pcs := make([]uintptr, 32)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	for {
		f, more := frames.Next()
		if _, m, ok := strings.Cut(f.Function, "/internal/store.(*Store)."); ok {
			m, _, _ = strings.Cut(m, ".")
			return m
		}
		if !more {
			return "其它"
		}
	}
}
