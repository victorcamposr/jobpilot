// Finds the questions of an application form. Each control gets a
// data-jp attribute (data-jp-opt for the options of a group) so Go can reach
// it again. Returns a JSON-serializable list.
(spec) => {
  let roots = spec.root ? Array.from(document.querySelectorAll(spec.root)) : [];
  // Nested matches would list a control twice: keep the outermost.
  roots = roots.filter((r) => !roots.some((o) => o !== r && o.contains(r)));
  if (roots.length === 0) roots = [document.body];
  const txt = (el) => (el ? (el.innerText || el.textContent || '') : '').replace(/\s+/g, ' ').trim();
  const ignored = (el) => (spec.ignore || []).some((s) => el.closest(s));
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
  const box = (el) => el.closest(spec.box || 'fieldset, [data-field-path], .application-question, .field');
  const boxLabel = (el) => {
    const b = box(el);
    if (!b) return '';
    const l = b.querySelector(spec.boxLabel || 'legend, label');
    return l ? txt(l) : '';
  };
  const byId = (id) => {
    try { return document.querySelector('label[for="' + CSS.escape(id) + '"]'); } catch (e) { return null; }
  };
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
  const labelOf = (el) => {
    const lb = el.getAttribute('aria-labelledby');
    if (lb) {
      const t = lb.split(/\s+/).map((id) => txt(document.getElementById(id))).join(' ').trim();
      if (t) return t;
    }
    if (el.id) {
      const l = byId(el.id);
      if (l && txt(l)) return txt(l);
    }
    const wrap = el.closest('label');
    if (wrap) {
      const inner = spec.wrapLabel && wrap.querySelector(spec.wrapLabel);
      if (inner && txt(inner)) return txt(inner);
      const t = txt(wrap);
      if (t) return t;
    }
    const b = boxLabel(el);
    if (b) return b;
    return el.getAttribute('aria-label') || el.getAttribute('placeholder') || el.getAttribute('name') || '';
  };
  const isRequired = (el, label, labelEl) => {
    if (el.required || el.getAttribute('aria-required') === 'true') return true;
    if (/[*✱]\s*$/.test(label)) return true;
    if (labelEl && /required/i.test(labelEl.className || '')) return true;
    const b = box(el);
    const l = b && b.querySelector(spec.boxLabel || 'legend, label');
    return !!(l && (/required/i.test(l.className || '') || /[*✱]\s*$/.test(txt(l))));
  };
  const optionLabel = (el) => {
    if (el.id) {
      const l = byId(el.id);
      if (l && txt(l)) return txt(l);
    }
    const wrap = el.closest('label');
    if (wrap && txt(wrap)) return txt(wrap);
    return el.value || el.getAttribute('aria-label') || '';
  };

  const fields = [];
  let n = 0;
  const groups = {};
  const controls = roots.flatMap((r) => Array.from(r.querySelectorAll('input, select, textarea')));
  for (const el of controls) {
    const type = (el.getAttribute('type') || el.tagName).toLowerCase();
    if (['hidden', 'submit', 'button', 'reset', 'image', 'search'].includes(type)) continue;
    if (ignored(el)) continue;
    if (/requiredInput/.test(el.className || '')) continue;
    if (!el.id && !el.name && el.tagName === 'INPUT' && type === 'text' && el.getAttribute('role') !== 'combobox') continue;
    const isFile = type === 'file';
    const isChoice = type === 'radio' || type === 'checkbox';
    if (!isFile && !isChoice && !shown(el)) continue;
    if ((isFile || isChoice) && !shown(box(el) || el.parentElement)) continue;

    if (isChoice) {
      // The hidden checkbox of a Yes / No button group is the group itself.
      if (el.closest(spec.buttons || '[class*="yesno"]')) continue;
      // A box with neither name nor id is a question of its own (two
      // anonymous consent boxes are not one group).
      const key = type + ':' + (el.name || el.id || ('anon' + n));
      let g = groups[key];
      if (!g) {
        g = { id: String(n++), kind: type, label: '', options: [], required: false, hint: el.name || el.id || '', multiple: type === 'checkbox' };
        g._els = [];
        groups[key] = g;
        fields.push(g);
      }
      g._els.push(el);
      continue;
    }
    const f = { id: String(n++), kind: 'text', label: labelOf(el), options: [], required: false, hint: [el.id, el.name, el.getAttribute('placeholder')].filter(Boolean).join(' '), maxLen: maxLenOf(el) };
    if (isFile) {
      f.kind = 'file';
      f.accept = el.getAttribute('accept') || '';
    } else if (el.tagName === 'SELECT') {
      f.kind = 'select';
      f.multiple = el.multiple;
      f.options = Array.from(el.options).map((o) => o.text.trim()).filter((t, i) => t && !(i === 0 && /^(select|selecione|choose|escolha|--|please select)/i.test(t)));
    } else if (el.tagName === 'TEXTAREA') {
      f.kind = 'textarea';
    } else if (el.getAttribute('role') === 'combobox') {
      f.kind = 'combobox';
    } else if (['email', 'tel', 'url', 'number', 'date'].includes(type)) {
      f.kind = type;
    }
    const labelEl = el.id ? byId(el.id) : null;
    f.required = isRequired(el, f.label, labelEl);
    // "Attach" buttons: the question is the label of the surrounding group.
    const grp = el.closest('[role="group"][aria-labelledby], [role="radiogroup"][aria-labelledby]');
    if (grp && (!f.label || /^(anexar|attach|upload|browse|choose file|selecionar arquivo|enviar arquivo|carregar)$/i.test(f.label))) {
      const t = grp.getAttribute('aria-labelledby').split(/\s+/).map((id) => txt(document.getElementById(id))).join(' ').trim();
      if (t) f.label = t;
      if (grp.getAttribute('aria-required') === 'true') f.required = true;
    }
    el.setAttribute('data-jp', f.id);
    fields.push(f);
  }
  for (const key of Object.keys(groups)) {
    const g = groups[key];
    const els = g._els;
    delete g._els;
    els.forEach((el, i) => {
      el.setAttribute('data-jp-opt', g.id + '.' + i);
      g.options.push(optionLabel(el));
    });
    let label = boxLabel(els[0]);
    const fs = els[0].closest('fieldset');
    if (!label && fs) label = txt(fs.querySelector('legend'));
    if (!label) {
      // No title: the question is the rest of the container's text
      // ("Do you agree to ...?" above a lone "I agree" box).
      const b = box(els[0]);
      if (b) {
        let t = txt(b);
        for (const o of g.options) t = t.split(o).join(' ');
        label = t.replace(/\s+/g, ' ').trim().slice(0, 300);
      }
    }
    g.label = label;
    g.required = els.some((el) => el.required || el.getAttribute('aria-required') === 'true') || /[*✱]\s*$/.test(label) || isRequired(els[0], label, null);
    if (g.kind === 'checkbox' && els.length > 1) g.kind = 'checkbox';
  }
  // Button groups (Ashby "Yes" / "No").
  for (const yn of roots.flatMap((r) => Array.from(r.querySelectorAll(spec.buttons || '[class*="yesno"]')))) {
    if (ignored(yn) || !shown(yn)) continue;
    const buttons = Array.from(yn.querySelectorAll('button'));
    if (buttons.length < 2) continue;
    const g = { id: String(n++), kind: 'buttons', label: boxLabel(yn), options: [], required: false, hint: '' };
    buttons.forEach((b, i) => {
      b.setAttribute('data-jp-opt', g.id + '.' + i);
      g.options.push(txt(b));
    });
    const b = box(yn);
    const l = b && b.querySelector(spec.boxLabel || 'legend, label');
    g.required = !!(l && (/required/i.test(l.className || '') || /[*✱]\s*$/.test(txt(l))));
    fields.push(g);
  }
  return fields;
}
