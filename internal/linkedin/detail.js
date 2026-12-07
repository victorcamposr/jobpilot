// Reads the posting shown on a LinkedIn page: the detail panel of a results
// page or a /jobs/view/<id>/ page. Class names are generated, so it leans on
// links, ARIA labels, data-view-name and the text layout of the top card.
() => {
  const txt = (el) => (el ? (el.innerText || el.textContent || '') : '').replace(/[ \t ]+/g, ' ').trim();
  const one = (el) => txt(el).replace(/\s+/g, ' ');
  const lines = (el) => txt(el).split('\n').map((s) => s.trim()).filter(Boolean);
  const inCard = (el) => !!el.closest('[componentkey^="job-card-component-ref-"], [data-occludable-job-id], .job-card-container');
  const out = { url: location.href, docTitle: document.title, jobId: '', company: '', title: '', meta: [], lines: [],
    applyLabel: '', applyText: '', applyHref: '', description: '', alreadyText: '', closedText: '', hasTopCard: false, companyLinks: [], chips: [] };
  const m = location.href.match(/[?&]currentJobId=(\d+)/) || location.href.match(/\/jobs\/view\/(?:[^/?#]*-)?(\d+)/);
  if (m) out.jobId = m[1];

  const applyLabelRe = /(candidatura simplificada|easy apply|site da empresa|company website|candidatar-se|^apply\b|solicitud sencilla)/i;
  const candidates = Array.from(document.querySelectorAll('[data-view-name="job-apply-button"], .jobs-apply-button, button[aria-label], a[aria-label]'))
    .filter((b) => !inCard(b))
    .filter((b) => b.matches('[data-view-name="job-apply-button"], .jobs-apply-button') || applyLabelRe.test(b.getAttribute('aria-label') || ''));
  const apply = candidates[0] || null;
  if (apply) {
    out.applyLabel = apply.getAttribute('aria-label') || '';
    out.applyText = one(apply);
    out.applyHref = apply.getAttribute('href') || '';
  }

  // The top card: the smallest box around the apply (or save) button that
  // also holds the company link and the "place · posted · applicants" line.
  const metaRe = /(·|•)/;
  const anchor = apply || document.querySelector('[data-view-name="job-save-button"]') ||
    Array.from(document.querySelectorAll('button[aria-label]')).find((b) => !inCard(b) && /^(salvar|save)\b/i.test(b.getAttribute('aria-label')));
  let top = null;
  for (let e = anchor; e && e !== document.body; e = e.parentElement) {
    const hasCompany = e.querySelector('a[href*="/company/"]');
    const hasMeta = Array.from(e.querySelectorAll('p, span, div')).some((p) => p.children.length > 0 && metaRe.test(one(p)) && one(p).length < 200);
    if (hasCompany && hasMeta) { top = e; break; }
  }
  if (!top) top = document.querySelector('.job-details-jobs-unified-top-card__container--two-pane, .jobs-unified-top-card, .job-view-layout');
  if (top) {
    out.hasTopCard = true;
    out.lines = lines(top);
    // Chips: the short links and labels under the meta line (Remote, Full-time).
    out.chips = Array.from(top.querySelectorAll('a, li, button'))
      .map((a) => one(a)).filter((t) => t && t.length <= 40);
    const companies = Array.from(top.querySelectorAll('a[href*="/company/"]'));
    out.companyLinks = companies.map((a) => a.getAttribute('href'));
    const named = companies.find((a) => one(a));
    if (named) out.company = one(named);
    if (!out.company) {
      const img = top.querySelector('img[alt]');
      const alt = img ? img.getAttribute('alt') : '';
      const mm = alt.match(/(?:logo da empresa|company logo for|logo de)\s+(.+?)\.?$/i);
      if (mm) out.company = mm[1];
    }
    // The meta line is the first short paragraph with separators.
    const paras = Array.from(top.querySelectorAll('p'));
    let mi = paras.findIndex((p) => metaRe.test(one(p)) && one(p).length < 200 && !p.querySelector('a[href*="/company/"]'));
    if (mi < 0) {
      const old = top.querySelector('.job-details-jobs-unified-top-card__primary-description-container, .jobs-unified-top-card__primary-description');
      if (old) out.meta = one(old).split(/\s*[·•]\s*/);
    } else {
      out.meta = one(paras[mi]).split(/\s*[·•]\s*/);
      for (let i = mi - 1; i >= 0; i--) {
        const t = one(paras[i]);
        if (t && t !== out.company && !paras[i].querySelector('a[href*="/company/"]')) { out.title = t; break; }
      }
    }
    const h1 = top.querySelector('h1');
    if (!out.title && h1) out.title = one(h1);
    const already = out.lines.find((l) => /(candidatura enviada|candidatou-se|voc[eê] se candidatou|^applied\b|application submitted|solicitud enviada)/i.test(l));
    if (already) out.alreadyText = already;
    const closed = out.lines.find((l) => /(n[ãa]o (est[áa] mais )?aceita(ndo)? candidaturas|no longer accepting applications|ya no se aceptan)/i.test(l));
    if (closed) out.closedText = closed;
  }

  // "About the job": the text box after the heading.
  const h = Array.from(document.querySelectorAll('h2, h3')).find((x) => /^(sobre a vaga|about the job|acerca del empleo)$/i.test(one(x)));
  let box = null;
  for (let e = h; e && e !== document.body && !box; e = e.parentElement) {
    box = e.querySelector('[data-testid="expandable-text-box"]');
  }
  if (!box) box = document.querySelector('[data-view-name="job-details-about-the-job"], #job-details, .jobs-description__content');
  if (box) out.description = txt(box).replace(/\n?\s*…?\s*(mais|more|ver mais|see more|show more)\s*$/i, '');
  return out;
}
