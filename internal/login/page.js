() => {
  const vis = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return false;
    const s = getComputedStyle(el);
    return s.visibility !== 'hidden' && s.display !== 'none' && Number(s.opacity) > 0.05;
  };
  document.querySelectorAll('[data-jp-login]').forEach((e) => e.removeAttribute('data-jp-login'));
  const attrs = (el) => [el.name, el.id, el.getAttribute('autocomplete'), el.placeholder,
    el.getAttribute('aria-label'), el.getAttribute('data-testid'), el.getAttribute('formcontrolname')]
    .join(' ').toLowerCase();
  const labelOf = (el) => {
    let t = '';
    if (el.id) {
      const l = document.querySelector('label[for="' + CSS.escape(el.id) + '"]');
      if (l) t = l.innerText;
    }
    if (!t && el.closest('label')) t = el.closest('label').innerText;
    return (t || '').toLowerCase();
  };
  const textish = (el) => ['text', 'email', 'tel', 'number', ''].includes((el.getAttribute('type') || '').toLowerCase());
  const inputs = [...document.querySelectorAll('input, textarea')].filter((e) => vis(e) && !e.disabled && !e.readOnly);
  const out = { email: false, emailValue: '', password: false, passwordValue: false, code: false, codeBoxes: 0, buttons: [] };

  const pw = inputs.find((e) => e.type === 'password');
  if (pw) {
    pw.setAttribute('data-jp-login', 'password');
    out.password = true;
    out.passwordValue = pw.value.length > 0;
  }
  const codeRe = /(one-time-code|\botp\b|\bpin\b|verification|verifica|c[oó]digo|\bcode\b|token|challenge)/;
  const boxes = inputs.filter((e) => textish(e) && Number(e.maxLength) === 1);
  if (boxes.length >= 4 && boxes.length <= 8) {
    boxes.forEach((b, i) => b.setAttribute('data-jp-login', 'code-' + i));
    out.code = true;
    out.codeBoxes = boxes.length;
  } else {
    const code = inputs.find((e) => textish(e) && e !== pw && (e.getAttribute('autocomplete') === 'one-time-code' ||
      codeRe.test(attrs(e)) || codeRe.test(labelOf(e))) && !/mail|user|login/.test(attrs(e)));
    if (code) {
      code.setAttribute('data-jp-login', 'code');
      out.code = true;
    }
  }
  const userRe = /(e-?mail|user|login|username|session_key|identifier|loginfmt|cpf)/;
  const em = inputs.find((e) => e !== pw && !e.hasAttribute('data-jp-login') && textish(e) &&
    (e.type === 'email' || userRe.test(attrs(e)) || /e-?mail|usu[aá]rio|login/.test(labelOf(e))));
  if (em) {
    em.setAttribute('data-jp-login', 'email');
    out.email = true;
    out.emailValue = em.value;
  }
  const clickables = [...document.querySelectorAll('button, input[type=submit], input[type=button], [role=button], a')].filter((e) => vis(e) && !e.disabled);
  clickables.forEach((b, i) => {
    const t = (b.innerText || b.value || b.getAttribute('aria-label') || '').trim().replace(/\s+/g, ' ');
    if (!t || t.length > 80) return;
    b.setAttribute('data-jp-login', 'btn-' + i);
    out.buttons.push({ id: 'btn-' + i, text: t, submit: b.type === 'submit' });
  });
  // A human check next to the form: Cloudflare Turnstile, reCAPTCHA v2,
  // hCaptcha (the widget text lives inside its iframe).
  out.humanCheck = !!document.querySelector('.cf-turnstile, [name="cf-turnstile-response"], iframe[src*="challenges.cloudflare.com"], .g-recaptcha:not([data-size="invisible"]), iframe[src*="hcaptcha.com"], .h-captcha');
  return out;
}
