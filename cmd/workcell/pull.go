// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omkhar/workcell/v2/internal/guest"
)

// manifest is what the guest says its work tree holds, judged entry by entry before any of it is written or compared (I8). The guest chose every path, so each is refused unless it is a plain relative path of sound components, and two paths that are the same under case folding are refused together: a launch host folds case (P6), and there the second would land on the first.
// Nothing the guest says beyond this is trusted; the bytes come later. The entries and their names are bounded by guest.MaxEntries and guest.MaxNames, the bytes of the files plus a block for every entry by limit: they can be no more than the session's image holds, its bytes plus a block for every inode it has (fetch).
type manifest struct {
	limit   int64
	entries []guest.Entry
	folded  map[string]bool
	names   int
	bytes   int64
}

// block is what one entry costs the host however little it holds, a block and an inode, as mount mode charges (I10).
const block = 4096

// add judges one entry and keeps it.
func (m *manifest) add(e guest.Entry) error {
	if len(m.entries) >= guest.MaxEntries {
		return fmt.Errorf("more than %d entries", guest.MaxEntries)
	} else if err := checkPath(e.Path); err != nil {
		return fmt.Errorf("path %s: %w", shown(e.Path), err)
	} else if e.Kind == guest.KindLink && (e.Target == "" || strings.IndexByte(e.Target, 0) >= 0) {
		return fmt.Errorf("link %s: the target is empty or holds NUL", shown(e.Path))
	} else if m.names += len(e.Path) + len(e.Target); m.names > guest.MaxNames {
		return fmt.Errorf("more than %d bytes of names", guest.MaxNames)
	} else if e.Size > m.limit-m.bytes-block { // never a sum: with sizes up to MaxInt64 one would wrap
		return fmt.Errorf("more than %d bytes of files and entries, a block for each, which the session's image cannot hold", m.limit)
	}
	m.bytes += e.Size + block
	key := fold(e.Path)
	if m.folded[key] {
		return fmt.Errorf("path %s: another path is the same under case folding", shown(e.Path))
	} else if m.folded == nil {
		m.folded = map[string]bool{}
	}
	m.folded[key] = true
	m.entries = append(m.entries, e)
	return nil
}

// checkPath refuses a path that could name anything but one entry beneath the directory the tree goes into: absolute, empty, holding NUL, not UTF-8, or with a component that is empty, ".", "..", or ".git" or ".hg" in any case: Mercurial obeys the hgrc in its .hg as git obeys what is in its .git.
func checkPath(p string) error {
	switch {
	case p == "":
		return errors.New("empty")
	case len(p) > guest.MaxPath:
		return fmt.Errorf("longer than %d bytes", guest.MaxPath)
	case strings.IndexByte(p, 0) >= 0:
		return errors.New("holds NUL")
	case !utf8.ValidString(p):
		return errors.New("not UTF-8")
	case p[0] == '/':
		return errors.New("absolute")
	}
	for _, c := range strings.Split(p, "/") {
		switch {
		case c == "":
			return errors.New("an empty component")
		case c == "." || c == "..":
			return fmt.Errorf("a %q component", c)
		case strings.EqualFold(c, ".git"), strings.EqualFold(c, ".hg"):
			return fmt.Errorf("a %s component", strings.ToLower(c))
		}
	}
	return nil
}

// fold maps s so that two strings are equal under strings.EqualFold exactly when their folds are equal: each rune goes to the smallest in its simple-fold orbit.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			least = min(least, f)
		}
		return least
	}, s)
}

// shown is a path the guest chose, fit for one line of output: quoted if a terminal could misread any of it.
func shown(p string) string {
	q := strconv.Quote(p)
	return map[bool]string{true: p, false: q}[q == `"`+p+`"`]
}
