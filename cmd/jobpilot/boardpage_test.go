package main

import "testing"

func TestBoardName(t *testing.T) {
	for raw, want := range map[string]string{
		"https://himalayas.app/companies/acme/jobs/go?utm_source=api": "himalayas",
		"https://www.weworkremotely.com/remote-jobs/acme-go":          "weworkremotely",
		"https://remoteok.com/remote-jobs/1":                          "remoteok",
	} {
		if got := boardName(raw); got != want {
			t.Errorf("boardName(%q) = %q, want %q", raw, got, want)
		}
	}
	if !sameBoard("https://himalayas.app/a", "https://www.himalayas.app/b") {
		t.Error("same host with www must be the same board")
	}
	if sameBoard("https://job-boards.greenhouse.io/acme/jobs/1", "https://himalayas.app/b") {
		t.Error("an ATS page is not the board")
	}
}
