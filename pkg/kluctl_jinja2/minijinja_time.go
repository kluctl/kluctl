package kluctl_jinja2

import (
	"fmt"
	"math"
	"strings"
	"time"
	_ "time/tzdata" // Make named timezones available even on systems without zoneinfo.

	mj "github.com/mitsuhiko/minijinja/minijinja-go/v2"
	"github.com/mitsuhiko/minijinja/minijinja-go/v2/value"
)

func registerTime(env *mj.Environment) {
	env.AddGlobal("time", value.FromMap(map[string]value.Value{
		"now": value.FromCallable(templateCallable(boundFunc(func(_ *mj.State, _ []value.Value) (value.Value, error) {
			return newTemplateTime(time.Now(), false), nil
		}))),
		"utcnow": value.FromCallable(templateCallable(boundFunc(func(_ *mj.State, _ []value.Value) (value.Value, error) {
			return newTemplateTime(time.Now().UTC(), false), nil
		}))),
		"parse_iso": value.FromCallable(templateCallable(boundFunc(func(_ *mj.State, args []value.Value) (value.Value, error) {
			s, err := stringArg(args[0], "s")
			if err != nil {
				return value.Undefined(), err
			}
			return parseTemplateTime(s)
		}, "s"))),
		"second": value.FromInt(int64(time.Second / time.Microsecond)),
		"minute": value.FromInt(int64(time.Minute / time.Microsecond)),
		"hour":   value.FromInt(int64(time.Hour / time.Microsecond)),
	}))
}

type templateTime struct {
	t     time.Time
	zoned bool
}

func newTemplateTime(t time.Time, zoned bool) value.Value {
	return value.FromObject(&templateTime{t: t.Truncate(time.Microsecond), zoned: zoned})
}

func parseTemplateTime(s string) (value.Value, error) {
	if len(s) > len(time.DateOnly) && s[len(time.DateOnly)] == ' ' {
		s = strings.Replace(s, " ", "T", 1)
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05-0700", "2006-01-02T15:04:05", "2006-01-02T15:04", time.DateOnly} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return newTemplateTime(t, layout == time.RFC3339 || strings.HasSuffix(layout, "-0700")), nil
		}
	}
	return value.Undefined(), fmt.Errorf("invalid ISO time %q", s)
}

func (t *templateTime) GetAttr(string) value.Value { return value.Undefined() }

func (t *templateTime) String() string {
	layout := "2006-01-02T15:04:05"
	if t.t.Nanosecond() != 0 {
		layout += ".000000"
	}
	if t.zoned {
		layout += "-07:00"
	}
	return t.t.Format(layout)
}

func (t *templateTime) wallTime(loc *time.Location) time.Time {
	return time.Date(t.t.Year(), t.t.Month(), t.t.Day(), t.t.Hour(), t.t.Minute(), t.t.Second(), t.t.Nanosecond(), loc)
}

// MiniJinja uses ObjectCmp for ordering but only compares built-in values
// and map projections for equality. Project the comparison key for == and !=.
func (t *templateTime) Map() map[string]value.Value {
	stamp := t.wallTime(time.UTC)
	if t.zoned {
		stamp = t.t.UTC()
	}
	return map[string]value.Value{"__time": value.FromString(stamp.Format(time.RFC3339Nano)), "__zoned": value.FromBool(t.zoned)}
}

func (t *templateTime) ObjectCmp(other value.Object) (int, bool) {
	o, ok := other.(*templateTime)
	if !ok || t.zoned != o.zoned {
		return 0, false
	}
	if !t.zoned {
		return t.wallTime(time.UTC).Compare(o.wallTime(time.UTC)), true
	}
	return t.t.Compare(o.t), true
}

func (t *templateTime) CallMethod(_ value.State, name string, args []value.Value, kwargs map[string]value.Value) (value.Value, error) {
	switch name {
	case "as_timezone":
		args, err := bindArgs(args, kwargs, "tz")
		if err != nil {
			return value.Undefined(), err
		}
		tz, err := stringArg(args[0], "tz")
		if err != nil {
			return value.Undefined(), err
		}
		loc, err := time.LoadLocation(tz)
		if err != nil {
			return value.Undefined(), err
		}
		stamp := t.t
		if !t.zoned {
			stamp = t.wallTime(time.Local)
		}
		return newTemplateTime(stamp.In(loc), true), nil
	case "add", "subtract":
		args, err := bindArgs(args, kwargs, "delta")
		if err != nil {
			return value.Undefined(), err
		}
		delta, ok := args[0].AsFloat()
		if !ok || math.IsNaN(delta) || math.Abs(delta) >= float64(math.MaxInt64/int64(time.Microsecond)) {
			return value.Undefined(), fmt.Errorf("delta must be a duration in microseconds")
		}
		if name == "subtract" {
			delta = -delta
		}
		return newTemplateTime(t.t.Add(time.Duration(math.RoundToEven(delta))*time.Microsecond), t.zoned), nil
	case "weekday", "hour", "minute", "second", "nanosecond":
		if _, err := bindArgs(args, kwargs); err != nil {
			return value.Undefined(), err
		}
		switch name {
		case "weekday":
			return value.FromInt(int64((t.t.Weekday() + 6) % 7)), nil
		case "hour":
			return value.FromInt(int64(t.t.Hour())), nil
		case "minute":
			return value.FromInt(int64(t.t.Minute())), nil
		case "second":
			return value.FromInt(int64(t.t.Second())), nil
		default:
			return value.FromInt(int64(t.t.Nanosecond())), nil
		}
	default:
		return value.Undefined(), value.ErrUnknownMethod
	}
}
