'use strict';
// The relay's admin page. Names come from servers, so they are shown with
// textContent only.
(() => {
  const $ = (id) => document.getElementById(id);
  let key = localStorage.getItem('relayAdminKey') || sessionStorage.getItem('relayAdminKey') || '';
  let timer = null;

  async function api(method, path, body) {
    const res = await fetch('/admin/api/' + path, {
      method,
      headers: { Authorization: 'Bearer ' + key, 'Content-Type': 'application/json' },
      body: body ? JSON.stringify(body) : undefined,
    });
    if (res.status === 401) { signOut('That admin key is wrong.'); throw new Error('signed out'); }
    if (!res.ok) throw new Error((await res.text()).trim() || res.statusText);
    return res.status === 204 ? null : res.json();
  }

  function when(t) {
    if (!t || t.startsWith('0001')) return 'never';
    const d = new Date(t);
    return d.toLocaleString();
  }

  function item(main, meta, buttons) {
    const li = document.createElement('li');
    const left = document.createElement('div');
    for (const [cls, text] of main) {
      const s = document.createElement('div');
      s.className = cls; s.textContent = text; left.appendChild(s);
    }
    const m = document.createElement('div'); m.className = 'meta'; m.textContent = meta; left.appendChild(m);
    li.appendChild(left);
    const right = document.createElement('div'); right.className = 'row';
    for (const b of buttons) right.appendChild(b);
    li.appendChild(right);
    return li;
  }

  function button(text, cls, onClick) {
    const b = document.createElement('button');
    b.textContent = text; if (cls) b.className = cls;
    b.addEventListener('click', async () => {
      b.disabled = true;
      try { await onClick(); $('error').textContent = ''; } catch (e) { if (e.message !== 'signed out') $('error').textContent = e.message; }
      b.disabled = false;
      load();
    });
    return b;
  }

  function empty(ul, text) {
    const li = document.createElement('li'); li.className = 'empty'; li.textContent = text; ul.appendChild(li);
  }

  async function load() {
    let data;
    try { data = await api('GET', 'sites'); } catch (e) { if (e.message !== 'signed out') $('error').textContent = e.message; return; }
    $('error').textContent = '';
    const pending = $('pending'); pending.replaceChildren();
    for (const p of data.pending) {
      pending.appendChild(item(
        [['match', p.match], ['name', p.name || 'Unnamed server']],
        'Asked ' + when(p.asked) + ' from ' + p.ip,
        [button('Approve', 'primary', () => api('POST', 'sites/' + p.id + '/approve')),
         button('Refuse', 'danger', () => api('DELETE', 'sites/' + p.id))]));
    }
    if (!data.pending.length) empty(pending, 'No server is waiting.');

    const approved = $('approved'); approved.replaceChildren();
    for (const a of data.approved) {
      const online = (data.online || {})[a.id] > 0;
      approved.appendChild(item(
        [['name', a.name || 'Unnamed server']],
        (online ? 'Connected now' : 'Last seen ' + when(a.last_seen)) + ' · code ' + a.id.slice(0, 4).toUpperCase() + '-' + a.id.slice(4, 8).toUpperCase() + ' · added ' + when(a.added),
        [button('Remove', 'danger', async () => {
          if (!confirm('Remove ' + (a.name || 'this server') + '? Its remote viewing stops until you approve it again.')) return;
          await api('DELETE', 'sites/' + a.id);
        })]));
    }
    if (!data.approved.length) empty(approved, 'No server approved yet. Servers that use the join key do not appear here.');

    const n = data.codes.length;
    $('codes').textContent = n ? n + ' unused code' + (n > 1 ? 's' : '') + ', the next runs out ' + when(data.codes[0].expires) + '.' : '';
  }

  function show() {
    const signedIn = !!key;
    $('login').hidden = signedIn;
    $('admin').hidden = !signedIn;
    clearInterval(timer);
    if (signedIn) { load(); timer = setInterval(load, 5000); } else { $('key').focus(); }
  }

  function signOut(msg) {
    key = '';
    localStorage.removeItem('relayAdminKey');
    sessionStorage.removeItem('relayAdminKey');
    $('login-error').textContent = msg || '';
    show();
  }

  $('signin').addEventListener('click', () => {
    key = $('key').value.trim();
    if (!key) return;
    $('key').value = '';
    ($('remember').checked ? localStorage : sessionStorage).setItem('relayAdminKey', key);
    $('login-error').textContent = '';
    show();
  });
  $('key').addEventListener('keydown', (e) => { if (e.key === 'Enter') $('signin').click(); });
  $('signout').addEventListener('click', () => signOut());
  $('newcode').addEventListener('click', async () => {
    try {
      const r = await api('POST', 'codes', { note: $('note').value });
      $('code').textContent = r.code;
      $('note').value = '';
      load();
    } catch (e) { if (e.message !== 'signed out') $('error').textContent = e.message; }
  });
  show();
})();
