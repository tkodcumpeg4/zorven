package main

import (
	"slices"
	"testing"
)

func TestAddMailboxes(t *testing.T) {
	base := []string{"info", "abuse"}
	got := addMailboxes(base, "# kisiler\nAda.Yilmaz # ekip\r\ninfo\n\nx@y.example\n.bas\niki kelime\nada.yilmaz\n")
	if want := []string{"info", "abuse", "ada.yilmaz"}; !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if len(base) != 2 {
		t.Fatal("temel liste degismemeli")
	}
}
