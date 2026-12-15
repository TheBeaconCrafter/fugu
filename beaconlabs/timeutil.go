package beaconlabs

import (
	"strconv"
	"time"
)

// NormalizeTime converts a timestamp as stored by the plugin into Unix
// milliseconds. The plugin writes System.currentTimeMillis() almost
// everywhere, but its unban/unmute path binds a java.sql.Timestamp into the
// BIGINT punishments.end_time column, which MariaDB stores as a number like
// 20250503113632 (yyyyMMddHHmmss, proxy-local time). Small values are treated
// as Unix seconds, exactly like PunishmentService.parseTimestamp.
//
// 0 (and negative values) mean "no time" and are returned as 0.
func NormalizeTime(v int64, loc *time.Location) int64 {
	if v <= 0 {
		return 0
	}
	if loc == nil {
		loc = time.Local
	}
	s := strconv.FormatInt(v, 10)
	if len(s) == 14 {
		if t, err := time.ParseInLocation("20060102150405", s, loc); err == nil {
			return t.UnixMilli()
		}
	}
	if v > 1_000_000_000_000 {
		return v
	}
	return v * 1000
}
