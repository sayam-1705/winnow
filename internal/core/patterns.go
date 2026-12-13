package core

import "regexp"

// RotatedLogRe matches the names of archived (rotated) log files such as
// syslog.1, kern.log.2.gz or auth.log.old. Both the scanner and the
// privileged helper use it, so the helper only ever deletes what the scanner
// is allowed to propose.
var RotatedLogRe = regexp.MustCompile(`\.(gz|xz|bz2|zst|old|[0-9]+)$`)
