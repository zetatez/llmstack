package auth

import (
	"strings"
	"testing"
)

func TestHashAndCheckPassword(t *testing.T) {
	h, err := HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}
	if h == "correct-horse-battery" || !strings.HasPrefix(h, "$2") {
		t.Fatalf("hash must be bcrypt, got %q", h)
	}
	if !CheckPassword(h, "correct-horse-battery") {
		t.Fatal("correct password must verify")
	}
	if CheckPassword(h, "wrong-password") {
		t.Fatal("wrong password must not verify")
	}
	// 同一密码两次哈希不同（随机盐）
	h2, _ := HashPassword("correct-horse-battery")
	if h == h2 {
		t.Fatal("bcrypt hashes should differ by salt")
	}
}

func TestNormalizeAndValidateEmail(t *testing.T) {
	if got := NormalizeEmail("  User@Example.COM "); got != "user@example.com" {
		t.Fatalf("NormalizeEmail = %q", got)
	}
	valid := []string{"a@b.com", "user.name+tag@sub.example.org"}
	for _, e := range valid {
		if !ValidEmail(e) {
			t.Fatalf("ValidEmail(%q) = false, want true", e)
		}
	}
	invalid := []string{"", "no-at", "a@b", "@b.com", "a@", "a b@c.com", "a@b..com"}
	for _, e := range invalid {
		if ValidEmail(e) {
			t.Fatalf("ValidEmail(%q) = true, want false", e)
		}
	}
}
