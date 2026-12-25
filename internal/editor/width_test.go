// SPDX-License-Identifier: GPL-3.0-only

package editor

import "testing"

func TestRuneWidth(t *testing.T) {
	for r, want := range map[rune]int{
		'a': 1, 'é': 1, '́': 0, '­': 1, '​': 0, '‍': 0,
		'中': 2, '한': 2, 'ᅠ': 0, 'ｱ': 1, 'Ａ': 2, '😀': 2, '🦀': 2, '⌚': 2, '☺': 1,
		'\x01': 2, '→': 1, '\U0001fae8': 2, // shaking face, Unicode 15
	} {
		if got := runeWidth(r); got != want {
			t.Errorf("%U %q: %d, want %d", r, r, got, want)
		}
	}
}
