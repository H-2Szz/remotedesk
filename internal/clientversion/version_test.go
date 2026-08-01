package clientversion

import (
	"strconv"
	"strings"
	"testing"
)

func TestString(t *testing.T) {
	value := String()
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		t.Fatalf("String() = %q, want major.minor.patch", value)
	}
	for _, part := range parts {
		if _, err := strconv.Atoi(part); err != nil {
			t.Fatalf("String() = %q, contains a non-numeric component", value)
		}
	}
}
