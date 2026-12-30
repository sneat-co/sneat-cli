package mcpserver

import (
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // Windows has no time zone database of its own
)

const (
	dateLayout  = time.DateOnly
	clockLayout = "2006-01-02T15:04"
	// maxTitleBytes is the calendar's own limit. It counts bytes, so a title
	// in Cyrillic holds about half as many letters.
	maxTitleBytes = 100
	// maxDays is the longest period that one events_list covers.
	maxDays = 62
)

var weekdays = map[string]time.Weekday{
	"mo": time.Monday, "tu": time.Tuesday, "we": time.Wednesday, "th": time.Thursday,
	"fr": time.Friday, "sa": time.Saturday, "su": time.Sunday,
}

type eventCreateInput struct {
	OperationID string   `json:"operation_id,omitempty" jsonschema:"Generate a fresh lowercase UUID for each new action. Reuse it for retries of that same action only."`
	SpaceID     string   `json:"space_id" jsonschema:"Exact authorized calendar Space ID known in this conversation and connection. Discover with spaces_list if unresolved."`
	Title       string   `json:"title" jsonschema:"short, at most 100 bytes"`
	Start       string   `json:"start" jsonschema:"local date and time in time_zone, like 2027-01-12T15:00. For a weekly event, the first one"`
	End         string   `json:"end" jsonschema:"local date and time in time_zone, like 2027-01-12T16:00. If the person gave no end, ask, or use one hour after the start and say so"`
	TimeZone    string   `json:"time_zone" jsonschema:"IANA name of the zone that start and end are in, like Europe/Dublin. Use the place of the event. If it is unclear, ask"`
	Weekly      []string `json:"repeats_weekly_on,omitempty" jsonschema:"weekdays, only for an event that repeats every week. The weekday of start must be one of them"`
}

// event checks the input and resolves its times. A wrong time is worse than a
// question, so anything doubtful is refused.
func (in eventCreateInput) event() (event NewEvent, err error) {
	event = NewEvent{SpaceID: in.SpaceID, Title: strings.TrimSpace(in.Title), TimeZone: in.TimeZone, WeeklyOn: in.Weekly}
	if event.Title == "" {
		return event, invalid("The title is empty.")
	}
	if len(event.Title) > maxTitleBytes {
		return event, invalid("The title is too long: %d bytes, and the calendar takes %d.", len(event.Title), maxTitleBytes)
	}
	zone, err := loadZone(in.TimeZone)
	if err != nil {
		return event, err
	}
	if event.Start, err = localTime("start", in.Start, zone); err != nil {
		return event, err
	}
	if event.End, err = localTime("end", in.End, zone); err != nil {
		return event, err
	}
	if !event.End.After(event.Start) {
		return event, invalid("The end is not after the start.")
	}
	if len(in.Weekly) > 0 {
		if !slices.ContainsFunc(in.Weekly, func(day string) bool { return weekdays[day] == event.Start.Weekday() }) {
			return event, invalid("The start is on a %s, which is not in repeats_weekly_on.", event.Start.Weekday())
		}
		if !event.End.Before(event.Start.AddDate(0, 0, 1)) {
			return event, invalid("A weekly event must end within a day of its start.")
		}
	}
	return event, nil
}

func loadZone(name string) (*time.Location, error) {
	zone, err := time.LoadLocation(name)
	if err != nil || name == "" || name == "Local" {
		return nil, invalid("time_zone must be an IANA name like Europe/Dublin.")
	}
	return zone, nil
}

// localTime reads a time on the clock of zone. A UTC offset is accepted only
// if the zone has that offset then. Otherwise it is unclear which of the two
// is meant.
func localTime(field, value string, zone *time.Location) (time.Time, error) {
	for _, layout := range []string{clockLayout, clockLayout + ":05"} {
		if t, err := time.ParseInLocation(layout, value, zone); err == nil {
			if t.Format(layout) != value {
				return t, invalid("The %s does not exist in this time zone: the clock is moved forward over it that day. Ask the person for another time.", field)
			}
			return checkedTime(field, t)
		}
	}
	for _, layout := range []string{clockLayout + "Z07:00", time.RFC3339} {
		if t, err := time.Parse(layout, value); err == nil {
			t = t.In(zone)
			if t.Format(clockLayout) != value[:len(clockLayout)] {
				return t, invalid("The %s has a UTC offset that time_zone does not have then. Send the local time without an offset.", field)
			}
			return checkedTime(field, t)
		}
	}
	return time.Time{}, invalid("The %s must be a date and time like 2027-01-12T15:00.", field)
}

// checkedTime refuses what the calendar cannot hold. It stores the time on the
// clock and the zone, which do not tell apart the two times that an hour has
// when the clock is moved back.
func checkedTime(field string, t time.Time) (time.Time, error) {
	if happensTwice(t) {
		return t, invalid("The %s is in an hour that comes twice that day, because the clock is moved back. The calendar cannot tell the two apart. Ask the person for a time outside that hour.", field)
	}
	if t.Second() != 0 || t.Nanosecond() != 0 {
		return t, invalid("The %s must be a whole minute.", field)
	}
	return t, nil
}

type eventsListInput struct {
	SpaceID  string `json:"space_id" jsonschema:"Exact authorized calendar Space ID known in this conversation and connection. Discover with spaces_list if unresolved."`
	From     string `json:"from" jsonschema:"first date, YYYY-MM-DD"`
	To       string `json:"to" jsonschema:"last date, included, YYYY-MM-DD. At most 62 days after from"`
	TimeZone string `json:"time_zone,omitempty" jsonschema:"IANA name of the zone that the days are in, like Europe/Dublin. If left out, the Space's own zone applies"`
	Cursor   string `json:"cursor,omitempty" jsonschema:"next_cursor of the page before"`
}

func (in eventsListInput) query() (query EventsQuery, err error) {
	query = EventsQuery(in)
	from, err := time.Parse(dateLayout, in.From)
	if err != nil {
		return query, invalid("from must be a date like 2027-01-12.")
	}
	to, err := time.Parse(dateLayout, in.To)
	if err != nil {
		return query, invalid("to must be a date like 2027-01-12.")
	}
	if to.Before(from) || to.After(from.AddDate(0, 0, maxDays)) {
		return query, invalid("to must be on or after from, and at most %d days after it.", maxDays)
	}
	if in.TimeZone != "" {
		_, err = loadZone(in.TimeZone)
	}
	return query, err
}

// happensTwice reports whether the clock of t's zone shows the same time at
// another moment. That can only be with the offset of the day before or after.
func happensTwice(t time.Time) bool {
	_, offset := t.Zone()
	for _, near := range []time.Time{t.AddDate(0, 0, -1), t.AddDate(0, 0, 1)} {
		_, other := near.Zone()
		twin := t.Add(time.Duration(offset-other) * time.Second)
		if !twin.Equal(t) && twin.Format(clockLayout) == t.Format(clockLayout) {
			return true
		}
	}
	return false
}
