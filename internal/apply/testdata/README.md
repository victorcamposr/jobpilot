# Form fixtures

Rendered application forms saved from real public job postings (Greenhouse in
Portuguese and English, Lever, Ashby), cut down to the form element. Scripts,
iframes, images, external links, inline styles and captcha attributes were
removed, input values emptied and the phone country list dropped, so the
files load offline and hold no personal data. They were saved before any
field was filled.

Without their scripts the type-to-search lists (react-select, Ashby's
location) do not open: the tests check discovery and the plain controls.

`linkedin-easyapply-*.html` are LinkedIn Easy Apply dialogs (a server-driven
React form with generated class names, inside `<dialog open>`), saved while
signed in and scrubbed: class and style attributes, icons, images and links
removed, the person's name, e-mail, phone, city and resume file names
replaced by fake ones, the phone country list cut to a few entries. The
contact step keeps the values LinkedIn prefills; the questions step is the
"Additional Questions" page of a public posting.

`linkedin-easyapply-upload.html` is the "Additional Questions" page of a
public posting with a required upload box (transcripts) that is not the
resume picker and a salary question asked in US dollars; values, links and
the typed answers were removed.

`ashby-yesno.html` is a hand-written Ashby form with a Yes / No button group
and the hidden checkbox Ashby keeps inside it, as seen on a live posting.

`greenhouse-email-code.html` is hand-written: a form that, after the first
submit, asks for the 8-character code Greenhouse e-mails
(`fieldset#email-verification`, one box per character, as in the board's
script) and confirms only when the right code is typed.

`generic-steps.html` is hand-written after lp.cloudwalk.io: no `<form>`, two
steps, the second opened by a "Next: questions" button.

`gupy-questions.html` and `gupy-additional.html` are hand-written after two
pages of a Gupy application seen on a live posting (company and answers made
up): the company's questions, each an `h3` above a textarea named after the
question, with the "update your data" dialog Gupy lays over the page; and
the "Dados adicionais" radios (referral, current employee).

`solides-complete.html` and `solides-missing.html` are hand-written after the
Sólides resume page as seen for two live postings (companies and data made
up): the side bar that lists the required fields still empty, and the job
data block of the posting page.
