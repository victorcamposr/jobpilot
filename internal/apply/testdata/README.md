# Form fixtures

Rendered application forms saved from real public job postings (Greenhouse in
Portuguese and English, Lever, Ashby), cut down to the form element. Scripts,
iframes, images, external links, inline styles and captcha attributes were
removed, input values emptied and the phone country list dropped, so the
files load offline and hold no personal data. They were saved before any
field was filled.

Without their scripts the type-to-search lists (react-select, Ashby's
location) do not open: the tests check discovery and the plain controls.
