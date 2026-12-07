// Lists the job cards of a LinkedIn results page: the job id and the text
// lines of each card. Works on the current layout (componentkey
// job-card-component-ref-<id>) and the older one (data-occludable-job-id).
() => {
  const lines = (el) => (el.innerText || el.textContent || '')
    .split('\n').map((s) => s.replace(/\s+/g, ' ').trim()).filter(Boolean);
  const out = [];
  const seen = new Set();
  const add = (id, el) => {
    if (!id || seen.has(id)) return;
    seen.add(id);
    out.push({ id, lines: lines(el) });
  };
  for (const el of document.querySelectorAll('[componentkey^="job-card-component-ref-"]')) {
    // The key repeats on nested elements: keep the outermost.
    if (el.parentElement && el.parentElement.closest('[componentkey="' + el.getAttribute('componentkey') + '"]')) continue;
    add(el.getAttribute('componentkey').replace('job-card-component-ref-', ''), el);
  }
  for (const el of document.querySelectorAll('[data-occludable-job-id], .job-card-container[data-job-id]')) {
    add(el.getAttribute('data-occludable-job-id') || el.getAttribute('data-job-id'), el);
  }
  return out;
}
