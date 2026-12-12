package main

import "testing"

func TestNaturalSortOrder(t *testing.T) {
	cases := []struct {
		a, b string
		want bool // a before b
	}{
		{"S01E02", "S01E10", true},
		{"S01E10", "S01E02", false},
		{"Episode 9", "Episode 10", true},
		{"file_a", "file_b", true},
		{"Show.S01E04.1080p", "Show_S01E04_1080p", false}, // equivalents, not less
		{"photo_1.jpg", "photo_2.jpg", true},
		{"photo_9.jpg", "photo_10.jpg", true},
		{"2 Fast", "Fast", true}, // digits sort before text
		{"a", "A", false},        // case-insensitive
		{"", "a", true},
		{"a", "", false},
	}
	for _, c := range cases {
		if got := naturalLess(c.a, c.b); got != c.want {
			t.Errorf("naturalLess(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestSortBundleMessagesIsStableForEqualNames(t *testing.T) {
	msgs := []BundleMessage{
		{FileName: "same.jpg", MessageID: 1},
		{FileName: "same.jpg", MessageID: 2},
		{FileName: "S01E10.mkv", MessageID: 3},
		{FileName: "S01E02.mkv", MessageID: 4},
	}
	sortBundleMessages(msgs)

	if msgs[0].MessageID != 4 || msgs[1].MessageID != 3 {
		t.Fatalf("episodes out of order: %+v", msgs)
	}
	if msgs[2].MessageID != 1 || msgs[3].MessageID != 2 {
		t.Fatalf("equal names must keep arrival order: %+v", msgs)
	}
}

func TestSeparatorNormalisation(t *testing.T) {
	// Dots, dashes and spaces must compare like underscores.
	if naturalLess("a.b", "a-b") || naturalLess("a-b", "a_b") || naturalLess("a b", "a_b") {
		t.Fatal("separators should be equivalent")
	}
	if !naturalLess("S01E09", "S01E10") {
		t.Fatal("numeric segments should compare as integers")
	}
}
