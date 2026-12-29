package ops

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/united-pooh/anicamp/server/internal/store"
)

type conflictError struct{ object, field string }

func (c conflictError) Error() string {
	return fmt.Sprintf("%s的%s后来又改过，没有动", c.object, c.field)
}

// Undo 撤销一项改动。
func (s *Service) Undo(op Op, changeID int64) (*Result, error) {
	return s.change(op, func(e *edit) error {
		c, err := e.st.GetChange(changeID)
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("没有编号 %d 的改动", changeID)
		}
		if err != nil {
			return err
		}
		if c.UndoneAt != "" {
			return errors.New("这一项已经撤销过了")
		}
		return e.undo(c)
	})
}

// UndoCall 撤销一整次修改：撤销过的跳过，后来又改过的不动并列出来。
func (s *Service) UndoCall(op Op, callID int64) (*Result, error) {
	return s.change(op, func(e *edit) error {
		cs, err := e.st.ChangesOfCall(callID)
		if err != nil {
			return err
		}
		if len(cs) == 0 {
			return fmt.Errorf("记录 %d 没有可以撤销的改动", callID)
		}
		for i := len(cs) - 1; i >= 0; i-- {
			if cs[i].UndoneAt != "" {
				continue
			}
			var conflict conflictError
			if err := e.undo(&cs[i]); errors.As(err, &conflict) {
				e.res.Conflicts = append(e.res.Conflicts, conflict.Error())
			} else if err != nil {
				return err
			}
		}
		if len(e.res.Changes) > 0 {
			return nil
		}
		if len(e.res.Conflicts) > 0 {
			return errors.New(strings.Join(e.res.Conflicts, "；"))
		}
		return errors.New("这次修改已经撤销过了")
	})
}

func (e *edit) undo(c *store.Change) error {
	conflict := conflictError{c.Object, FieldName(c.Field)}
	switch c.Field {
	case store.FieldTitle, store.FieldSummary:
		var restore, applied string
		if err := decode(c, &restore, &applied); err != nil {
			return err
		}
		now, err := e.st.GetOverride(c.Kind, c.ObjectID, c.Field)
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%s已经不在库里了", c.Object)
		}
		if err != nil {
			return err
		}
		if now != applied {
			return conflict
		}
		if err := e.setText(c.Kind, c.ObjectID, c.Field, restore); err != nil {
			return err
		}
	case store.FieldMikan:
		var restore, applied mikanState
		if err := decode(c, &restore, &applied); err != nil {
			return err
		}
		w, err := e.st.GetWork(c.ObjectID)
		if err != nil {
			return gone(c, err)
		}
		if w.MikanID != applied.ID {
			return conflict
		}
		if err := e.setMikan(w, func() error {
			return e.st.SetWorkSource(w.ID, restore.ID, restore.State, restore.Candidates, restore.Error)
		}); err != nil {
			return err
		}
	case store.FieldSeries:
		var restore, applied seriesState
		if err := decode(c, &restore, &applied); err != nil {
			return err
		}
		w, err := e.st.GetWork(c.ObjectID)
		if err != nil {
			return gone(c, err)
		}
		if w.SeriesID != applied.ID {
			return conflict
		}
		if restore.ID > 0 {
			if err := e.st.RestoreSeries(restore.ID, restore.Name); err != nil {
				return err
			}
		}
		if err := e.setSeries(w, restore.ID, restore.Order); err != nil {
			return err
		}
		if err := e.st.DeleteEmptySeries(); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%s不能撤销", FieldName(c.Field))
	}
	return e.st.MarkUndone(c.ID, e.op.Username)
}

func gone(c *store.Change, err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("%s已经不在库里了", c.Object)
	}
	return err
}

func decode(c *store.Change, restore, applied any) error {
	if err := errors.Join(json.Unmarshal([]byte(c.Restore), restore), json.Unmarshal([]byte(c.Applied), applied)); err != nil {
		return fmt.Errorf("记录 %d 读不出来：%w", c.ID, err)
	}
	return nil
}
