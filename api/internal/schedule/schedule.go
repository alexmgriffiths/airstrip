// Package schedule turns what a person types into an EventBridge Scheduler
// expression, and back into a sentence. It accepts the shapes people reach
// for: plain "every 15 minutes", "every day at 02:00", "every weekday at
// 06:30", "every monday at 09:00", a five-field crontab line, or a
// ready-made rate(...) / cron(...) expression.
package schedule

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ErrInvalid wraps every parse failure so callers can map it to a 400.
var ErrInvalid = errors.New("invalid schedule")

// Normalized is the expression as EventBridge wants it plus a description.
type Normalized struct {
	Expression string // "cron(0 9 ? * MON-FRI *)" or "rate(15 minutes)"
	Text       string // "every weekday at 09:00 UTC"
}

var (
	rateRe  = regexp.MustCompile(`^rate\(\s*(\d+)\s+(minute|minutes|hour|hours|day|days)\s*\)$`)
	everyRe = regexp.MustCompile(`^every\s+(\d+)?\s*(minute|minutes|hour|hours|day|days)$`)
	cronRe  = regexp.MustCompile(`^cron\((.+)\)$`)
	// "every day at 02:00", "every weekday at 6:30 utc", "every monday at 9".
	atRe    = regexp.MustCompile(`^every\s+(day|weekday|weekdays|weekend|weekends|sun|mon|tue|wed|thu|fri|sat|sunday|monday|tuesday|wednesday|thursday|friday|saturday)\s+at\s+(\d{1,2})(?::(\d{2}))?\s*(?:utc)?$`)
	fieldRe = regexp.MustCompile(`^[0-9A-Za-z*?,\-/#L W]+$`)
)

var dayNames = []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"}

// Normalize parses in and returns the expression and a description.
func Normalize(in string) (Normalized, error) {
	s := strings.TrimSpace(strings.ToLower(in))
	if s == "" {
		return Normalized{}, fmt.Errorf("%w: it is empty", ErrInvalid)
	}
	if m := rateRe.FindStringSubmatch(s); m != nil {
		return rate(m[1], m[2])
	}
	if m := everyRe.FindStringSubmatch(s); m != nil {
		n := m[1]
		if n == "" {
			n = "1"
		}
		return rate(n, m[2])
	}
	if m := atRe.FindStringSubmatch(s); m != nil {
		hour, _ := strconv.Atoi(m[2])
		minute := 0
		if m[3] != "" {
			minute, _ = strconv.Atoi(m[3])
		}
		if hour > 23 || minute > 59 {
			return Normalized{}, fmt.Errorf("%w: the time must be between 00:00 and 23:59 (UTC)", ErrInvalid)
		}
		dow := "*"
		switch d := m[1]; d {
		case "day":
		case "weekday", "weekdays":
			dow = "1-5"
		case "weekend", "weekends":
			dow = "0,6"
		default:
			for i, name := range dayNames {
				if strings.HasPrefix(d, strings.ToLower(name)) {
					dow = strconv.Itoa(i)
				}
			}
		}
		return fromCrontab([]string{strconv.Itoa(minute), strconv.Itoa(hour), "*", "*", dow})
	}
	if m := cronRe.FindStringSubmatch(s); m != nil {
		fields := strings.Fields(m[1])
		if len(fields) != 6 {
			return Normalized{}, fmt.Errorf("%w: a cron(...) expression needs six fields (minute hour day-of-month month day-of-week year)", ErrInvalid)
		}
		return fromSix(fields)
	}
	fields := strings.Fields(s)
	if len(fields) == 5 {
		return fromCrontab(fields)
	}
	return Normalized{}, fmt.Errorf("%w: use \"every 15 minutes\", \"every day at 02:00\", \"every weekday at 09:00\", a five-field cron line like \"0 9 * * 1-5\", or rate(...) / cron(...)", ErrInvalid)
}

func rate(nStr, unit string) (Normalized, error) {
	n, err := strconv.Atoi(nStr)
	if err != nil || n < 1 {
		return Normalized{}, fmt.Errorf("%w: the interval must be a whole number of at least 1", ErrInvalid)
	}
	unit = strings.TrimSuffix(unit, "s")
	if unit == "minute" && n < 5 {
		return Normalized{}, fmt.Errorf("%w: the shortest interval is every 5 minutes", ErrInvalid)
	}
	plural := unit
	if n != 1 {
		plural += "s"
	}
	text := "every " + plural
	if n != 1 {
		text = fmt.Sprintf("every %d %s", n, plural)
	}
	return Normalized{Expression: fmt.Sprintf("rate(%d %s)", n, plural), Text: text}, nil
}

// fromCrontab converts the five-field form everyone knows. EventBridge wants
// six fields, exactly one of day-of-month / day-of-week as "?", and names or
// 1-7 for weekdays where crontab uses 0-6.
func fromCrontab(f []string) (Normalized, error) {
	minute, hour, dom, month, dow := f[0], f[1], f[2], f[3], f[4]
	switch {
	case dow == "*" || dow == "?":
		dow = "?"
	case dom == "*" || dom == "?":
		dom = "?"
	default:
		return Normalized{}, fmt.Errorf("%w: pick a day of the month or a day of the week, not both", ErrInvalid)
	}
	if dow != "?" {
		dow = weekdayNames(dow)
	}
	return fromSix([]string{minute, hour, dom, month, dow, "*"})
}

// weekdayNames maps crontab's 0-6 (Sunday = 0 or 7) onto SUN..SAT so the
// expression reads the same to a person and to EventBridge.
func weekdayNames(field string) string {
	parts := strings.Split(field, ",")
	for i, p := range parts {
		base, step, hasStep := strings.Cut(p, "/")
		var out []string
		for _, r := range strings.Split(base, "-") {
			if n, err := strconv.Atoi(r); err == nil && n >= 0 && n <= 7 {
				out = append(out, dayNames[n%7])
			} else {
				out = append(out, strings.ToUpper(r))
			}
		}
		parts[i] = strings.Join(out, "-")
		if hasStep {
			parts[i] += "/" + step
		}
	}
	return strings.Join(parts, ",")
}

func fromSix(f []string) (Normalized, error) {
	for i := range f {
		f[i] = strings.ToUpper(f[i])
		if !fieldRe.MatchString(f[i]) {
			return Normalized{}, fmt.Errorf("%w: field %q has characters cron does not understand", ErrInvalid, f[i])
		}
	}
	dom, dow := f[2], f[4]
	if (dom == "?") == (dow == "?") {
		return Normalized{}, fmt.Errorf("%w: exactly one of day-of-month and day-of-week must be \"?\"", ErrInvalid)
	}
	if err := checkRange(f[0], 0, 59, "minute"); err != nil {
		return Normalized{}, err
	}
	if err := checkRange(f[1], 0, 23, "hour"); err != nil {
		return Normalized{}, err
	}
	expr := "cron(" + strings.Join(f, " ") + ")"
	return Normalized{Expression: expr, Text: describe(f)}, nil
}

// checkRange rejects plain numbers outside the field's range; lists, ranges
// and steps are left to EventBridge, which reports them at deploy time.
func checkRange(field string, lo, hi int, name string) error {
	if n, err := strconv.Atoi(field); err == nil && (n < lo || n > hi) {
		return fmt.Errorf("%w: %s must be between %d and %d", ErrInvalid, name, lo, hi)
	}
	return nil
}

// describe renders the common shapes as a sentence and falls back to the
// raw expression for anything exotic.
func describe(f []string) string {
	minute, hour, dom, month, dow := f[0], f[1], f[2], f[3], f[4]
	if month != "*" {
		return "cron(" + strings.Join(f, " ") + ")"
	}
	m, mOK := atoi(minute)
	h, hOK := atoi(hour)
	at := func() string { return fmt.Sprintf("at %02d:%02d UTC", h, m) }
	// "any day": either field may carry the "?" as long as the other is "*".
	daily := (dom == "*" && dow == "?") || (dom == "?" && dow == "*")

	switch {
	case strings.HasPrefix(minute, "*/") && hour == "*" && daily:
		return "every " + strings.TrimPrefix(minute, "*/") + " minutes"
	case mOK && strings.HasPrefix(hour, "*/") && daily:
		return fmt.Sprintf("every %s hours at :%02d", strings.TrimPrefix(hour, "*/"), m)
	case mOK && hour == "*" && daily:
		return fmt.Sprintf("every hour at :%02d", m)
	case mOK && hOK && daily:
		return "every day " + at()
	case mOK && hOK && dom == "?":
		return "every " + weekdayText(dow) + " " + at()
	case mOK && hOK && dow == "?" && dom != "*":
		if d, ok := atoi(dom); ok {
			return fmt.Sprintf("on the %s of every month %s", ordinal(d), at())
		}
	}
	return "cron(" + strings.Join(f, " ") + ")"
}

var longDay = map[string]string{"SUN": "Sunday", "MON": "Monday", "TUE": "Tuesday", "WED": "Wednesday", "THU": "Thursday", "FRI": "Friday", "SAT": "Saturday"}

func weekdayText(dow string) string {
	switch dow {
	case "MON-FRI":
		return "weekday"
	case "SAT,SUN", "SUN,SAT":
		return "weekend day"
	}
	parts := strings.Split(dow, ",")
	for i, p := range parts {
		if name, ok := longDay[p]; ok {
			parts[i] = name
		}
	}
	return strings.Join(parts, ", ")
}

func ordinal(n int) string {
	suffix := "th"
	switch {
	case n%100 >= 11 && n%100 <= 13:
	case n%10 == 1:
		suffix = "st"
	case n%10 == 2:
		suffix = "nd"
	case n%10 == 3:
		suffix = "rd"
	}
	return strconv.Itoa(n) + suffix
}

func atoi(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil
}
