package main

import (
	"strconv"
	"time"
)

// WeekIndex uses floor division, including the week immediately before epoch.
func WeekIndex(now, epoch time.Time) int64 {
	d := now.UTC().Unix() - epoch.UTC().Unix()
	w := d / (7 * 86400)
	if d%(7*86400) < 0 {
		w--
	}
	return w
}
func rotateIndex(i int, w int64, n int) int {
	r := w % int64(n)
	if r < 0 {
		r += int64(n)
	}
	return (i + int(r)) % n
}

type rotationOverride struct {
	Value    int64
	Provided bool
}

func (r *rotationOverride) String() string { return strconv.FormatInt(r.Value, 10) }
func (r *rotationOverride) Set(s string) error {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return err
	}
	r.Value = n
	r.Provided = true
	return nil
}
