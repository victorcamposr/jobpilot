// Finds the questions of the current LinkedIn Easy Apply step. The dialog is
// a server-driven React form with generated class names: each question sits
// in a box keyed "easyApplyFieldFocus_...", the text is a label, an
// aria-label or the paragraph above the control, and a radio option is a
// role="radio" box with the option text in a paragraph. The resume picker
// and the "follow the company" box are left to the adapter.
// Returns the same list as discover.js.
(spec) => {
  const dialogs = Array.from(document.querySelectorAll('dialog[open], [role="dialog"]'));
  const root = dialogs.find((d) => d.querySelector('[data-view-name="unified-apply"], [data-sdui-screen*="easyapply" i]')) ||
    document.querySelector('.jobs-easy-apply-modal');
  if (!root) return [];
  const txt = (el) => (el ? (el.innerText || el.textContent || '') : '').replace(/\s+/g, ' ').trim();
  const shown = (el) => {
    if (!el) return false;
    const r = el.getBoundingClientRect();
    if (r.width === 0 && r.height === 0) return false;
    for (let e = el; e && e !== document.documentElement; e = e.parentElement) {
      const cs = getComputedStyle(e);
      if (cs.display === 'none' || cs.visibility === 'hidden') return false;
    }
    return true;
  };
  const box = (el) => el.closest('[componentkey^="easyApplyFieldFocus"], .fb-dash-form-element, [data-test-form-element], fieldset') || el.parentElement;
  const isResume = (el) => !!el.closest('fieldset') && !!el.closest('fieldset').querySelector('[data-view-name="preview-document"], [data-view-name*="document"]');
  const isFollow = (el) => !!el.closest('[data-view-name*="follow"]') || /(siga a empresa|follow )/i.test((el.closest('[role="checkbox"]') || el).getAttribute('aria-label') || '') || /(siga a empresa|seguir a empresa|follow\s|seguir\s)/i.test(txt(box(el)) + ' ' + txt(el.closest('label')) + ' ' + txt(el.parentElement && el.parentElement.parentElement));
  // The paragraph or legend just above a control, inside its box or right
  // before it.
  const above = (el) => {
    const b = box(el);
    const legend = b && b.querySelector('legend');
    if (legend && txt(legend)) return txt(legend);
    for (let e = el; e && e !== root; e = e.parentElement) {
      for (let s = e.previousElementSibling; s; s = s.previousElementSibling) {
        if (s.matches('p, label, h3, h4, span') && txt(s)) return txt(s);
        const p = s.querySelector && Array.from(s.querySelectorAll('p, label')).filter((x) => txt(x)).pop();
        if (p) return txt(p);
      }
      if (e.matches('[componentkey^="easyApplyFieldFocus"]')) break;
    }
    return '';
  };
  const labelFor = (el) => {
    if (!el.id) return null;
    try { return root.querySelector('label[for="' + CSS.escape(el.id) + '"]'); } catch (e) { return null; }
  };
  const fields = [];
  let n = 0;
  const star = (s) => /[*✱]\s*$/.test(s);
  const unstar = (s) => s.replace(/\s*[*✱]\s*$/, '').trim();

  // The most characters a text box takes: its maxlength, or a counter
  // under it ("26/20", "26 de 20 caracteres") named by aria-describedby.
  const maxLenOf = (el) => {
    let n = el.maxLength > 0 && el.maxLength < 100000 ? el.maxLength : 0;
    for (const id of (el.getAttribute('aria-describedby') || '').split(/\s+/).filter(Boolean)) {
      const d = document.getElementById(id);
      if (!d) continue;
      // One leaf at a time: "0/20" and "0 de 20" side by side read "0/200 de 20".
      for (const leaf of [d, ...d.querySelectorAll('*')].filter((e) => !e.children.length)) {
        const m = (leaf.textContent || '').trim().match(/^\d+\s*(?:\/|de|of)\s*(\d+)(?:\s*(?:caracteres|characters))?$/i);
        if (m && (!n || Number(m[1]) < n)) n = Number(m[1]);
      }
    }
    return n;
  };

  for (const el of root.querySelectorAll('input, select, textarea')) {
    const type = (el.getAttribute('type') || el.tagName).toLowerCase();
    if (['hidden', 'submit', 'button', 'reset', 'image', 'file', 'radio', 'checkbox'].includes(type)) continue;
    if (!shown(el)) continue;
    const l = labelFor(el);
    let label = (l && txt(l)) || '';
    if (!label) label = el.getAttribute('aria-label') || '';
    if (!label) label = above(el);
    const f = { id: String(n++), kind: 'text', label: unstar(label), options: [], required: !!el.required || el.getAttribute('aria-required') === 'true' || star(label),
      hint: [el.id, el.name, el.getAttribute('placeholder')].filter(Boolean).join(' '), value: el.value || '', maxLen: maxLenOf(el) };
    if (el.tagName === 'SELECT') {
      f.kind = 'select';
      f.options = Array.from(el.options).filter((o) => !o.disabled && o.value !== '').map((o) => o.text.trim());
      f.value = el.selectedIndex >= 0 && el.options[el.selectedIndex] && el.options[el.selectedIndex].value !== '' ? el.options[el.selectedIndex].text.trim() : '';
    } else if (el.tagName === 'TEXTAREA') {
      f.kind = 'textarea';
    } else if (el.getAttribute('role') === 'combobox' || el.getAttribute('aria-autocomplete')) {
      f.kind = 'text';
      el.setAttribute('data-jp-typeahead', '1');
    } else if (['email', 'tel', 'url', 'number', 'date'].includes(type)) {
      f.kind = type;
    }
    el.setAttribute('data-jp', f.id);
    fields.push(f);
  }

  // Radio groups and checkboxes, grouped by name.
  const groups = {};
  for (const el of root.querySelectorAll('input[type="radio"], input[type="checkbox"]')) {
    if (isResume(el)) continue;
    const type = el.getAttribute('type');
    if (type === 'checkbox' && isFollow(el)) continue;
    const key = type + ':' + (el.name || el.id);
    let g = groups[key];
    if (!g) {
      g = { id: String(n++), kind: type, label: '', options: [], required: false, hint: el.name || '', multiple: type === 'checkbox', _els: [] };
      groups[key] = g;
      fields.push(g);
    }
    g._els.push(el);
  }
  for (const key of Object.keys(groups)) {
    const g = groups[key];
    const els = g._els;
    delete g._els;
    let label = '';
    els.forEach((el, i) => {
      // Click the visible option box when there is one: the input is hidden.
      const opt = el.closest('[role="radio"], [role="checkbox"]') || el;
      opt.setAttribute('data-jp-opt', g.id + '.' + i);
      const l = labelFor(el);
      let t = l ? txt(l) : '';
      if (!t && opt !== el) t = txt(opt);
      if (!t) {
        const p = el.parentElement && Array.from(el.parentElement.querySelectorAll('p, span')).find((x) => txt(x));
        t = p ? txt(p) : (el.value && el.value !== 'on' ? el.value : '');
      }
      if (!t) {
        // The text next to the box, beside the input or beside one of its
        // wrappers: a radio without a role="radio" box is an input with an
        // empty <label for> in one div and its text in the next one.
        for (let e = opt, up = 0; e && !t && up < 2 && !e.matches('fieldset, [role="radiogroup"]'); e = e.parentElement, up++) {
          for (let s = e.nextElementSibling; s && !t; s = s.nextElementSibling) t = txt(s);
        }
      }
      g.options.push(t);
      if (!label && opt !== el && opt.getAttribute('aria-label') && opt.getAttribute('aria-label') !== t) label = opt.getAttribute('aria-label');
    });
    const fs = els[0].closest('fieldset');
    const q = above(fs || els[0]);
    if (q) label = q;
    if (!label && g.kind === 'checkbox' && els.length === 1) label = g.options[0];
    g.required = star(label) || els.some((el) => el.required || el.getAttribute('aria-required') === 'true') ||
      !!(fs && fs.getAttribute('aria-required') === 'true');
    g.label = unstar(label);
  }

  // Upload boxes other than the resume picker ("Please upload a copy of
  // your transcripts.*"): a paragraph, the accepted types and an upload
  // button, with no file input until clicked. A required one is reported so
  // the step is not left half done; optional ones are skipped.
  for (const b of root.querySelectorAll('button')) {
    if (b.matches('[data-view-name="upload-document-unify"]') || !/^(carregar|upload|subir|enviar arquivo)\b/i.test(txt(b))) continue;
    if (!shown(b)) continue;
    const ps = Array.from(b.parentElement ? b.parentElement.querySelectorAll(':scope > p') : []);
    const label = ps.length ? txt(ps[0]) : '';
    if (!label || !star(label)) continue;
    b.setAttribute('data-jp', String(n));
    fields.push({ id: String(n++), kind: 'file', label: unstar(label), options: [], required: true, hint: 'upload box', value: '' });
  }
  return fields;
}
