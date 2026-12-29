// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package collector

import (
	"strings"
	"unicode/utf8"
)

// sanitizeLabelValue returns s unchanged when it is already valid UTF-8, or
// replaces each run of invalid UTF-8 bytes with U+FFFD so Prometheus metric
// construction cannot panic on untrusted /proc or BMC strings.
func sanitizeLabelValue(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "\uFFFD")
}
