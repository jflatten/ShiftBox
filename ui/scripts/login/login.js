const password = document.getElementById('password');
const toggle = document.getElementById('password-visibility');
const email = document.getElementById('login');
const helper = location.hash === '#helper' || location.hash.startsWith('#helper:');
const notice = document.getElementById(location.hash.replace(/^#(helper:)?/, ''));

// Fragments only customize the local form. Dex and the controller validate proof.
const verification = location.hash === '#verify-settings' || location.hash === '#verify-users';
if (verification && email && password) {
  const settings = location.hash === '#verify-settings';
  const heading = document.querySelector('h1');
  heading.textContent = 'Verify local sign-in';
  document.title = 'Verify local sign-in · ShiftBox';
  const help = document.createElement('p');
  help.id = 'verification-help';
  help.textContent = 'Enter your local administrator email and password to confirm you can sign in without your organization’s provider.';
  heading.after(help);
  email.setAttribute('aria-describedby', help.id);
  const options = document.createElement('a');
  options.id = 'login-options';
  options.href = settings ? '/settings/?section=external' : '/users/?review=link';
  options.textContent = settings ? 'Cancel and return to Settings' : 'Cancel and return to Users';
  password.form.after(options);
  password.form.action += location.hash;
}

// Only the active management issuer has this block. Keep the native Dex
// password form usable even if the provider lookup fails or never returns.
const provider = document.getElementById('provider');
if (provider && !verification) {
  const link = provider.querySelector('a');
  if (helper) {
    link.href = '/auth/external?return=helper';
    password.form.action += location.hash;
  }
  fetch('/auth/options', {cache: 'no-store'})
    .then(response => response.ok ? response.json() : null)
    .then(options => {
      if (typeof options?.label !== 'string' || !options.label.trim()) return;
      document.getElementById('provider-label').textContent = options.label.trim();
      provider.hidden = false;
    })
    .catch(() => { /* Local sign-in remains available. */ });
}

if (email && notice?.classList.contains('session-notice')) {
  notice.classList.add('visible');
  email.setAttribute('aria-describedby', notice.id);
}

if (password && toggle) {
  const form = password.form;
  const submit = form.querySelector('button[type="submit"]');

  toggle.addEventListener('click', () => {
    const visible = password.type === 'password';
    password.type = visible ? 'text' : 'password';
    toggle.setAttribute('aria-pressed', String(visible));
  });

  form.addEventListener('submit', () => {
    submit.disabled = true;
  });

  window.addEventListener('pageshow', () => {
    submit.disabled = false;
  });
}
