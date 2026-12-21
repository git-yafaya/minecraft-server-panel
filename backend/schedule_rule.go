package main

import (
	"slices"
	"strings"
	"time"
)

const scheduleDateTime = "2006-01-02T15:04"

type scheduleRule struct {
	Type          string   `json:"type"`
	Times         []string `json:"times,omitempty"`
	Weekdays      []int    `json:"weekdays,omitempty"`
	IntervalHours int      `json:"intervalHours,omitempty"`
	StartAt       string   `json:"startAt,omitempty"`
	At            string   `json:"at,omitempty"`
}

func validScheduleTime(layout, value string) bool {
	t, err := time.Parse(layout, value)
	return err == nil && t.Format(layout) == value && (layout == "15:04" || t.Year() >= 1)
}

func (r *scheduleRule) validate() error {
	switch r.Type {
	case "daily", "weekly":
		if len(r.Times) == 0 {
			return invalid("请至少选择一个本地时刻")
		}
		for _, t := range r.Times {
			if !validScheduleTime("15:04", t) {
				return invalid("时刻请使用 HH:mm")
			}
		}
		slices.Sort(r.Times)
		r.Times = slices.Compact(r.Times)
		if r.Type == "weekly" {
			if len(r.Weekdays) == 0 {
				return invalid("请选择每周执行的星期")
			}
			for _, day := range r.Weekdays {
				if day < 0 || day > 6 {
					return invalid("星期须在 0–6 范围内")
				}
			}
			slices.Sort(r.Weekdays)
			r.Weekdays = slices.Compact(r.Weekdays)
		}
	case "interval":
		if r.IntervalHours < 1 || r.IntervalHours > 24 || !validScheduleTime(scheduleDateTime, r.StartAt) {
			return invalid("请选择 1–24 小时间隔以及本地起始日期和时刻")
		}
	case "once":
		if !validScheduleTime(scheduleDateTime, r.At) {
			return invalid("请选择一次性任务的本地日期和时刻")
		}
	default:
		return invalid("未知的计划规则")
	}
	return nil
}

// wall 的 UTC 字段表示墙上时刻。在有序的实际时区区间内，回拨取首次，跳时取缺口结束点。
func resolveWallTime(wall time.Time, loc *time.Location) time.Time {
	period := wall.Add(-24 * time.Hour).In(loc)
	for {
		_, offset := period.Zone()
		candidate := wall.Add(-time.Duration(offset) * time.Second).In(loc)
		if candidate.Before(period) {
			return period
		}
		_, end := period.ZoneBounds()
		if end.IsZero() || candidate.Before(end) {
			return candidate
		}
		if !end.After(period) {
			// Go 的远期 POSIX 时区规则可能在年界返回与当前点相同的区间末端。
			if _, actual := candidate.Zone(); actual == offset {
				return candidate
			}
			period = period.Add(time.Minute)
			continue
		}
		period = end
	}
}

func (r scheduleRule) next(after time.Time) *time.Time {
	loc := after.Location()
	y, m, d := after.Date()
	switch r.Type {
	case "once":
		wall, _ := time.Parse(scheduleDateTime, r.At)
		at := resolveWallTime(wall, loc)
		if at.After(after) {
			return &at
		}
	case "interval":
		first, _ := time.Parse(scheduleDateTime, r.StartAt)
		wall := time.Date(y, m, d, after.Hour(), after.Minute(), after.Second(), 0, time.UTC)
		step := int64(r.IntervalHours) * 3600
		aligned := first.Unix() + max(int64(0), (wall.Unix()-first.Unix())/step)*step
		for {
			at := resolveWallTime(time.Unix(aligned, 0).UTC(), loc)
			if at.After(after) {
				return &at
			}
			aligned += step
		}
	case "daily", "weekly":
		day := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		for ; ; day = day.AddDate(0, 0, 1) {
			if r.Type == "weekly" && !slices.Contains(r.Weekdays, int(day.Weekday())) {
				continue
			}
			for _, value := range r.Times {
				hm, _ := time.Parse("15:04", value)
				wall := day.Add(time.Duration(hm.Hour()*60+hm.Minute()) * time.Minute)
				at := resolveWallTime(wall, loc)
				if at.After(after) {
					return &at
				}
			}
		}
	}
	return nil
}

type scheduleNotice struct {
	Seconds int    `json:"seconds"`
	Message string `json:"message"`
}

func (n scheduleNotice) command() string {
	left := map[int]string{300: "5 分钟", 60: "1 分钟", 10: "10 秒"}
	return "say " + strings.ReplaceAll(n.Message, "{剩余}", left[n.Seconds])
}

type scheduleSpec struct {
	Name          string           `json:"name"`
	Enabled       bool             `json:"enabled"`
	Action        string           `json:"action"`
	Rule          scheduleRule     `json:"rule"`
	Commands      []string         `json:"commands,omitempty"`
	EmptyOnly     bool             `json:"emptyOnly,omitempty"`
	EmptyWait     string           `json:"emptyWait,omitempty"`
	Announcements []scheduleNotice `json:"announcements,omitempty"`
}

func (s *scheduleSpec) validate() error {
	var err error
	if s.Name, err = cleanEntryText(s.Name, 80, false); err != nil {
		return invalid("任务名称：" + err.Error())
	}
	if err = s.Rule.validate(); err != nil {
		return err
	}
	switch s.Action {
	case "start", "stop", "restart", "backup":
		if len(s.Commands) > 0 {
			return invalid("只有自定义指令任务可保存指令")
		}
	case "command":
		if len(s.Commands) == 0 {
			return invalid("请至少填写一行控制台指令")
		}
		for i, line := range s.Commands {
			cmd, e := consoleCommand(object{"action": "command", "command": line})
			if e != nil {
				return e
			}
			if s.EmptyOnly && len("execute unless entity @a run "+cmd) > 2048 {
				return invalid("选择「等空服时执行」时，单行指令不能超过 2019 字节")
			}
			s.Commands[i] = cmd
		}
	default:
		return invalid("未知的计划任务操作")
	}
	if s.Name == "" {
		names := map[string]string{"start": "定时开服", "stop": "定时停服", "restart": "定时重启", "backup": "定时备份", "command": "定时指令"}
		s.Name = names[s.Action]
	}
	if s.EmptyOnly {
		if s.Action == "start" {
			return invalid("开服任务不能选择等空服时执行")
		}
		if s.EmptyWait == "" {
			s.EmptyWait = "30m"
		}
		if s.EmptyWait != "30m" && s.EmptyWait != "2h" && s.EmptyWait != "24h" && (s.EmptyWait != "next" || s.Rule.Type == "once") {
			return invalid("请选择有效的空服等待上限")
		}
	}
	if len(s.Announcements) > 0 && (s.EmptyOnly || s.Action != "restart" && s.Action != "stop") {
		return invalid("提前公告只适用于到点直接执行的重启或停服任务。")
	}
	seen := map[int]bool{}
	for i := range s.Announcements {
		n := &s.Announcements[i]
		if seen[n.Seconds] || n.Seconds != 300 && n.Seconds != 60 && n.Seconds != 10 {
			return invalid("请选择不同的 5 分钟、1 分钟或 10 秒公告时间")
		}
		seen[n.Seconds] = true
		if strings.TrimSpace(n.Message) == "" {
			n.Message = "服务器将在 {剩余} 后重启"
			if s.Action == "stop" {
				n.Message = "服务器将在 {剩余} 后停服"
			}
		}
		if n.Message, err = cleanEntryText(n.Message, 500, true); err != nil {
			return invalid("游戏内公告：" + err.Error())
		}
		if _, err = consoleCommand(object{"action": "command", "command": n.command()}); err != nil {
			return err
		}
	}
	return nil
}
