// SPDX-License-Identifier: GPL-3.0-only

package editor

import "sort"

//go:generate go run gen_width.go ../../docs/unicode

type runeRange struct{ lo, hi rune }

// runeWidth is the number of terminal columns r occupies, from the Unicode
// tables in width_table.go, as wcwidth computes it.
func runeWidth(r rune) int {
	switch {
	case r < 0x20 || r == 0x7f:
		return 2 // shown as ^X
	case r < 0x300:
		return 1
	case in(r, zeroTable):
		return 0
	case in(r, wideTable):
		return 2
	}
	return 1
}

func in(r rune, t []runeRange) bool {
	i := sort.Search(len(t), func(i int) bool { return t[i].hi >= r })
	return i < len(t) && t[i].lo <= r
}

func stringWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeWidth(r)
	}
	return w
}
