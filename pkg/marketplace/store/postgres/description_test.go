package postgres_test

import (
	"strings"
)

func digestOf(c string) string { return "sha256:" + strings.Repeat(c, 64) }
