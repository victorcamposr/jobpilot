// Tells whether the page shows an application already sent, and returns the
// text that says so ('' when it does not): the "your application was sent"
// dialog after submit, the "Application status" card a posting shows once
// applied to (below the top card, so detail.js does not see it), or the
// apply button turned into "Applied". Cards of other postings are ignored.
() => {
  const one = (el) => (el ? (el.innerText || el.textContent || '') : '').replace(/\s+/g, ' ').trim();
  const sent = /(sua candidatura foi enviada|your application was sent|candidatura enviada|application submitted|application sent|solicitud enviada|tu solicitud se ha enviado)/i;
  const inCard = (el) => !!el.closest('[componentkey^="job-card-component-ref-"], [data-occludable-job-id], .job-card-container');
  for (const d of document.querySelectorAll('dialog[open], [role="dialog"], [role="alertdialog"]')) {
    const m = one(d).match(sent);
    if (m) return m[0];
  }
  const heading = Array.from(document.querySelectorAll('h1, h2, h3'))
    .find((h) => !inCard(h) && /^(status da candidatura|application status|estado de (la )?solicitud)$/i.test(one(h)));
  if (heading) {
    for (let e = heading.parentElement; e && e !== document.body; e = e.parentElement) {
      const t = one(e);
      const m = t.match(sent) || t.match(/\b(candidatou-se|applied(\s+\d+\s+\w+\s+ago)?)\b/i);
      if (m) return m[0];
      if (t.length > 600) break;
    }
  }
  const b = Array.from(document.querySelectorAll('button, a[role="button"], [data-view-name="job-apply-button"]'))
    .find((x) => !inCard(x) && /^(candidatou-se|applied|candidatura enviada)$/i.test(one(x)));
  return b ? one(b) : '';
}
