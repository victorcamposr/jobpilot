package apply

import (
	"encoding/json"

	"github.com/go-rod/rod"

	"github.com/victorcamposr/jobpilot/internal/guard"
)

const snapshotJS = `() => {
	const shown = (el) => {
		const r = el.getBoundingClientRect();
		if (r.width < 1 || r.height < 1 || r.bottom < 0 || r.right < 0) return false;
		for (let e = el; e && e !== document.documentElement; e = e.parentElement) {
			const cs = getComputedStyle(e);
			if (cs.display === 'none' || cs.visibility === 'hidden' || Number(cs.opacity) === 0) return false;
		}
		return true;
	};
	const frames = Array.from(document.querySelectorAll('iframe')).map((f) => {
		const r = f.getBoundingClientRect();
		return { src: f.src || '', visible: shown(f), width: Math.round(r.width), height: Math.round(r.height) };
	});
	const pw = Array.from(document.querySelectorAll('input[type="password"]')).some(shown);
	const text = (document.body ? document.body.innerText || '' : '').slice(0, 4000);
	return { url: location.href, title: document.title, text, frames, passwordField: pw };
}`

// Snapshot reads what challenge detection needs from the page.
func Snapshot(page *rod.Page) (guard.Snapshot, error) {
	var s guard.Snapshot
	res, err := page.Eval(snapshotJS)
	if err != nil {
		return s, err
	}
	err = json.Unmarshal([]byte(res.Value.JSON("", "")), &s)
	return s, err
}

// checkChallenge returns the challenge the page shows, if any. loginWall
// also counts a sign-in page (an ATS form never needs one).
func checkChallenge(page *rod.Page, loginWall bool) (*guard.Challenge, error) {
	s, err := Snapshot(page)
	if err != nil {
		return nil, err
	}
	if c, ok := guard.DetectChallenge(s); ok {
		return &c, nil
	}
	if loginWall {
		if c, ok := guard.LoginWall(s); ok {
			return &c, nil
		}
	}
	return nil, nil
}
