const $ = (s, root = document) => root.querySelector(s);
const main = $('#main'), dialog = $('#dialog');
let state, view = 'spools', filter = { text: '', material: '', archived: false };
let onScan = null, onScale = null; // set while a dialog waits for a device
let passive = false; // the open dialog only shows something, so a new tag may replace it
let busy = false;

// The colors in style.css follow this. The copy in the browser avoids a flash of the other colors.
function setTheme(theme) {
  document.documentElement.style.colorScheme = theme || 'light dark';
  localStorage.setItem('theme', theme ?? '');
}
setTheme(localStorage.getItem('theme'));

// --- helpers ---------------------------------------------------------------------------------

function h(tag, props = {}, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props ?? {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'style') el.style.cssText = v;
    else if (k in el && k !== 'list' && k !== 'form') el[k] = v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  el.append(...children.flat(3).filter(c => c !== null && c !== undefined && c !== false));
  return el;
}

class ApiError extends Error { constructor(m, code) { super(m); this.code = code; } }

async function api(method, path, body) {
  let r;
  try {
    r = await fetch('/api/' + path, { method, headers: body === undefined ? {} : { 'Content-Type': 'application/json' }, body: body === undefined ? undefined : JSON.stringify(body) });
  } catch { throw new ApiError('Das Programm antwortet nicht. Bitte neu starten.'); }
  const data = await r.json();
  if (!r.ok) throw new ApiError(data.error, data.code);
  return data;
}

// openDialog() takes the toast out of the page together with the old content, so keep hold of it.
const toastBox = $('#toast');
let toastTimer;
function toast(text) {
  const t = toastBox;
  // A modal dialog covers everything outside of it.
  (dialog.open ? dialog : document.body).append(t);
  t.textContent = text;
  t.classList.add('on');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => t.classList.remove('on'), Math.max(3500, text.length * 70));
}

// Runs an action of a button and shows its error. Blocks a second click meanwhile.
function act(fn, label) {
  return async e => {
    e.preventDefault();
    if (busy) return;
    const b = e.submitter ?? e.currentTarget, old = [...b.childNodes];
    busy = true;
    b.disabled = true;
    if (label) b.replaceChildren(label);
    try { await fn(e); } catch (err) { toast(err.message); console.error(err); } finally {
      busy = false;
      b.disabled = false;
      if (label) b.replaceChildren(...old);
    }
  };
}

const num = (v, digits = 0) => v === undefined || v === null ? '–' : v.toLocaleString('de-DE', { maximumFractionDigits: digits });
// Reads German and English notation: "1.012,5", "1012.5" and "1.000" for a thousand.
const parse = s => {
  s = s.trim();
  if (s.includes(',') || /^\d{1,3}(\.\d{3})+$/.test(s)) s = s.replaceAll('.', '').replace(',', '.');
  return s === '' ? undefined : Number(s);
};
const label = s => [s.brand, s.material_type, s.material_name].filter(Boolean).join(' ');
const full = s => s.full_weight ?? s.nominal_weight;
const rgb = c => /^#[0-9A-Fa-f]{6}/.test(c ?? '') ? c.slice(0, 7) : '';
const spoolIcon = (color, big) => h('span', { className: 'spool' + (rgb(color) ? '' : ' none') + (big ? ' big' : ''), style: rgb(color) ? '--c:' + rgb(color) : '', 'aria-hidden': 'true' });
const stationReads = () => (state.settings.station_tags || state.settings.reader === 'none') && state.settings.reader !== 'simulator' && state.station.connected && state.station.info.nfc;
const byId = id => state.spools.find(s => s.id === id);
const field = (title, input, cls = '') => h('label', { className: cls }, h('span', {}, title), input);

async function load() {
  const next = await api('GET', 'state');
  if (state && state.version !== next.version) return location.reload(); // a new version took over
  state = next;
  render();
}

// Asks about a board that the program must not open by itself, because it could be a printer.
let noticeShown = '';
function renderNotice() {
  const key = p => 'not-station ' + p.name + ' ' + p.product;
  const p = state.station.candidates?.find(p => !localStorage.getItem(key(p)));
  const now = p ? key(p) : '';
  if (now === noticeShown) return;
  noticeShown = now;
  const product = p?.product.replace(`(${p.name})`, '').trim();
  $('#notice').replaceChildren(...p ? [h('div', { className: 'panel' },
    h('p', {}, h('b', {}, `Ist das Gerät an ${p.name} deine Filament-Station?`), ` ${product ? `Es meldet sich als „${product}“. ` : ''}Wähle „Nein“, wenn dort ein Drucker angeschlossen ist, denn das Verbinden kann ihn neu starten.`),
    h('div', { className: 'row' },
      h('button', { className: 'primary', onclick: act(async () => { await api('POST', 'station/port', { port: p.name });
        // Settings that are open must not bring the old port back when they are saved.
        const select = $('[name=station_port]'), on = $('[name=station]');
        if (select) { if (![...select.options].some(o => o.value === p.name)) select.append(h('option', { value: p.name }, p.name)); select.value = p.name; on.checked = true; }
        toast(`Verbinde mit ${p.name} …`); }) }, 'Ja, verbinden'),
      h('button', { onclick: () => { localStorage.setItem(key(p), '1'); renderNotice(); } }, 'Nein')))] : []);
}

// Offers a new version until it is installed or put off.
let updateShown = '';
function renderUpdate() {
  const r = state.release, now = r && localStorage.getItem('later') !== r.version ? r.version : '';
  if (now === updateShown) return;
  updateShown = now;
  $('#update').replaceChildren(...now ? [h('div', { className: 'panel' },
    h('p', {}, h('b', {}, `Version ${r.version} ist verfügbar.`), ` Du benutzt ${state.version}. `, h('a', { href: r.page, target: '_blank', rel: 'noopener' }, 'Was ist neu?')),
    h('div', { className: 'row' }, updateButton(r), h('button', { onclick: () => { localStorage.setItem('later', r.version); renderUpdate(); } }, 'Später')))] : []);
}
const updateButton = r => r.install
  ? h('button', { className: 'primary', type: 'button', onclick: act(installUpdate, 'Lade herunter …') }, 'Jetzt aktualisieren')
  : h('a', { className: 'button', href: r.page, target: '_blank', rel: 'noopener' }, 'Zum Download');

async function installUpdate() {
  if (settingsDirty) throw new Error('Bitte zuerst die geänderten Einstellungen speichern.');
  await api('POST', 'update/install');
  // The page loads itself again as soon as the new version answers, see load().
  $('#update').replaceChildren(h('div', { className: 'panel' }, h('p', {}, 'Das Update ist eingespielt. Der Filament-Manager startet neu …')));
}

// --- pages -----------------------------------------------------------------------------------

// The settings are one form on several tabs, so changes on all of them are saved together.
const settingsTabs = { station: 'Filament-Station', readers: 'Reader und Farbscanner', printer: 'Drucker', general: 'Allgemein' };
let settingsTab = 'station', settingsDirty = false;

function showSettingsTab(id, focus) {
  settingsTab = id;
  for (const b of document.querySelectorAll('[role=tab]')) {
    const on = b.id === 'tab-' + id;
    b.setAttribute('aria-selected', on);
    b.tabIndex = on ? 0 : -1;
    if (on) b.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    if (on && focus) b.focus();
  }
  for (const el of document.querySelectorAll('[data-tab]')) el.hidden = el.dataset.tab !== id;
}

function setDirty(dirty) {
  settingsDirty = dirty;
  $('#unsaved').hidden = !dirty;
}

function render() {
  if (!settingsDirty) setTheme(state.settings.theme);
  renderNotice();
  renderUpdate();
  for (const b of document.querySelectorAll('nav button')) b.dataset.view === view ? b.setAttribute('aria-current', 'page') : b.removeAttribute('aria-current');
  const parts = [];
  if (state.scanner.connected) parts.push('Farbscanner bereit');
  else if (state.scanner.error) parts.push(state.scanner.error);
  if (state.station.connected) parts.push(state.station.via === 'usb' ? 'Station per USB' : 'Station im WLAN');
  else if (state.station.error) parts.push(state.station.error);
  if (state.settings.reader === 'simulator') parts.push('Reader wird simuliert');
  $('#devices').textContent = parts.join(' · ');
  // Typing in a field must survive an update that arrives meanwhile.
  if (main.contains(document.activeElement) && /INPUT|SELECT|TEXTAREA/.test(document.activeElement.tagName) && main.dataset.view === view) {
    if (view === 'spools') renderList();
    if (view === 'settings') renderStation();
    return;
  }
  if (view === 'settings' && main.dataset.view === view && settingsDirty) return renderStation(); // keep what is not saved yet
  const tabFocus = document.activeElement?.role === 'tab';
  if (settingsDirty) { settingsDirty = false; setTheme(state.settings.theme); }
  main.dataset.view = view;
  main.replaceChildren(...{ spools: spoolsPage, printer: printerPage, settings: settingsPage }[view]());
  if (view === 'spools') renderList();
  if (view === 'settings') {
    settingsDirty = false;
    renderStation();
    showSettingsTab(settingsTab, tabFocus);
  }
}

function spoolsPage() {
  const materials = [...new Set(state.spools.map(s => s.material_type))].sort();
  return [
    h('div', { className: 'row' }, h('h2', {}, 'Rollen'),
      h('button', { className: 'push', onclick: act(readTag, 'Lese Tag …') }, 'Tag lesen'),
      h('button', { onclick: act(() => eraseTag(), 'Lese Tag …') }, 'Tag löschen'),
      h('button', { onclick: () => editReels() }, 'Leerspulen'),
      h('button', { className: 'primary', onclick: () => editSpool({}) }, 'Neue Rolle')),
    state.spools.length > 0 && h('div', { className: 'filters' },
      h('input', { type: 'search', placeholder: 'Suchen nach Hersteller, Farbe, Lagerort …', 'aria-label': 'Suchen', value: filter.text, oninput: e => { filter.text = e.target.value; renderList(); } }),
      h('select', { 'aria-label': 'Material', onchange: e => { filter.material = e.target.value; renderList(); } },
        h('option', { value: '' }, 'Alle Materialien'), materials.map(m => h('option', { value: m, selected: m === filter.material }, m))),
      h('label', { className: 'check' }, h('input', { type: 'checkbox', checked: filter.archived, onchange: e => { filter.archived = e.target.checked; renderList(); } }), h('span', {}, 'Leere und archivierte zeigen'))),
    h('div', { className: 'list', id: 'list' }),
  ].filter(Boolean);
}

function renderList() {
  const list = $('#list');
  if (!list) return;
  if (state.spools.length === 0) {
    list.replaceChildren(h('div', { className: 'empty' }, spoolIcon('', true), h('b', {}, 'Noch keine Rollen'),
      h('p', { className: 'muted' }, 'Lege die erste Rolle an oder lies einen vorhandenen OpenPrintTag ein.')));
    return;
  }
  const words = filter.text.toLowerCase().split(/\s+/).filter(Boolean);
  const shown = state.spools.filter(s => {
    if (!filter.archived && s.archived) return false;
    if (filter.material && s.material_type !== filter.material) return false;
    const text = [s.id, label(s), s.color, s.location, s.notes, s.uid].join(' ').toLowerCase();
    return words.every(w => text.includes(w));
  });
  list.replaceChildren(...shown.length ? shown.map(spoolRow) : [h('div', { className: 'empty muted' }, 'Keine Rolle passt zur Suche.')]);
}

function spoolRow(s) {
  const tool = state.tools.find(t => t.spool_id === s.id);
  const tag = !s.uid ? h('span', { className: 'muted' }, 'Kein Tag') : s.tag_outdated ? h('span', { className: 'warn' }, 'Tag nicht aktuell') : h('span', { className: 'muted' }, 'Tag aktuell');
  return h('button', { className: 'item', onclick: () => showSpool(s.id) },
    spoolIcon(s.color),
    h('span', {}, h('b', {}, label(s)), h('br'), h('span', { className: 'muted small' }, [`Nr. ${s.id}`, s.location, tool && `Druckkopf ${tool.index}`, s.archived && 'archiviert'].filter(Boolean).join(' · '))),
    amount(s), h('span', { className: 'small' }, tag));
}

function amount(s) {
  const max = full(s);
  return h('span', { className: 'amount' }, `${num(s.remaining)} g`, max ? h('span', { className: 'muted' }, ` von ${num(max)} g`) : '',
    max ? h('meter', { min: 0, max, low: max * .2, optimum: max, value: s.remaining ?? 0, 'aria-label': 'Restmenge' }) : '');
}

// --- one spool -------------------------------------------------------------------------------

function openDialog(...content) {
  onScan = onScale = null;
  passive = false;
  dialog.replaceChildren(...content, toastBox);
  if (!dialog.open) dialog.showModal();
  dialog.scrollTop = 0;
}
dialog.addEventListener('close', () => { onScan = onScale = null; document.body.append(toastBox); dialog.replaceChildren(); });
const closeButton = (text = 'Schließen') => h('button', { type: 'button', onclick: () => dialog.close() }, text);

async function showSpool(id) {
  const s = byId(id);
  if (!s) return dialog.close();
  const weights = await api('GET', `spools/${id}/weights`);
  const tool = state.tools.find(t => t.spool_id === id);
  const range = (a, b) => a === undefined && b === undefined ? null : `${[a, b].filter(v => v !== undefined).map(v => num(v)).join(' bis ')} °C`;
  const facts = [['Farbe', s.color], ['TD-Wert', s.td !== undefined && num(s.td, 2)], ['Düse', range(s.nozzle_min, s.nozzle_max)], ['Bett', range(s.bed_min, s.bed_max)],
    ['Leergewicht Spule', s.empty_spool !== undefined && `${num(s.empty_spool, 1)} g`], ['Lagerort', s.location], ['Druckkopf', tool && String(tool.index)], ['Tag', s.uid && h('code', {}, s.uid)], ['Notizen', s.notes]].filter(f => f[1]);
  const weighed = h('div', { className: 'row', hidden: true }), weighedText = h('p', { role: 'status' });
  const takeWeight = h('button', { onclick: act(async () => {
    await api('POST', `spools/${s.id}/weight`, { gross: stationGrams(), source: 'scale' });
    await load();
    if (stationReads()) return writeTag(byId(s.id), { keep: true });
    await showSpool(s.id);
    toast('Gewicht gespeichert');
  }, 'Speichere …') }, 'Gewicht übernehmen');
  weighed.append(weighedText, takeWeight);
  const showWeighed = () => {
    const grams = s.uid && state.station.info?.uid === s.uid ? stationGrams() : undefined;
    weighed.hidden = !(grams >= 20);
    if (weighed.hidden) return;
    const net = s.empty_spool === undefined ? undefined : grams - s.empty_spool;
    weighedText.textContent = `Auf der Waage: ${num(grams, 1)} g` + (net === undefined ? '. Zum Berechnen fehlt das Leergewicht der Spule, wähle es unter „Gewicht“.' : net < -20 ? '. Das ist weniger als die leere Spule wiegt.' : `, davon ${num(Math.max(0, net), 1)} g Filament`);
    takeWeight.hidden = !(net >= -20);
    takeWeight.disabled = !state.scale.stable;
  };
  openDialog(h('div', { className: 'body' },
    h('div', { className: 'row' }, spoolIcon(s.color, true), h('div', {}, h('h2', { id: 'dialog-title' }, label(s)), h('p', { className: 'muted' }, `Nr. ${s.id}`)), h('div', { className: 'push', style: 'width:190px' }, amount(s))),
    h('dl', { className: 'facts' }, facts.map(([k, v]) => [h('dt', {}, k), h('dd', {}, v)])),
    s.tag_outdated && h('p', { className: 'warn' }, 'Die Rolle wurde geändert. Schreibe den Tag neu, damit er wieder stimmt.'),
    weighed,
    weights.length > 1 && h('details', {}, h('summary', {}, 'Gewichtsverlauf'), h('dl', { className: 'facts' }, weights.map(w => [h('dt', {}, new Date(w.at).toLocaleString('de-DE', { dateStyle: 'medium', timeStyle: 'short' })), h('dd', {}, `${num(w.remaining, 1)} g (${w.source})`)]))),
    h('div', { className: 'bar' },
      h('button', { className: 'primary', onclick: act(() => writeTag(s), 'Schreibe Tag …') }, s.uid ? 'Tag neu schreiben' : 'Tag schreiben'),
      h('button', { onclick: () => weigh(s) }, 'Gewicht'), h('button', { onclick: () => editSpool(s) }, 'Bearbeiten'),
      h('button', { onclick: () => editSpool(copyOf(s)) }, 'Kopieren'),
      h('span', { className: 'push' }), closeButton())));
  passive = true;
  onScale = showWeighed;
  showWeighed();
}

function copyOf(s) {
  const { id, uid, instance_uuid, remaining, full_weight, tag_outdated, created, updated, archived, ...rest } = s;
  return rest;
}

const numbers = ['td', 'density', 'diameter', 'nominal_weight', 'full_weight', 'empty_spool', 'nozzle_min', 'nozzle_max', 'preheat', 'bed_min', 'bed_max', 'remaining'];

function editSpool(s, note) {
  const text = (name, props = {}) => h('input', { name, value: s[name] ?? '', autocomplete: 'off', ...props });
  const number = (name, props = {}) => h('input', { name, inputMode: 'decimal', autocomplete: 'off', value: s[name] === undefined || s[name] === null ? '' : String(s[name]).replace('.', ','), ...props });
  const brands = [...new Set(state.spools.map(x => x.brand).filter(Boolean))].sort();
  const isNew = !s.id;
  const color = text('color', { placeholder: '#RRGGBB', maxLength: 9 }), picker = h('input', { type: 'color', value: rgb(s.color) || '#888888', 'aria-label': 'Farbe auswählen' });
  const icon = spoolIcon(s.color, true), scanInfo = h('span', { className: 'muted small', role: 'status' });
  const paint = () => { const c = rgb(color.value.startsWith('#') ? color.value : '#' + color.value); icon.className = 'spool big' + (c ? '' : ' none'); icon.style.cssText = c ? '--c:' + c : ''; if (c) picker.value = c.toLowerCase(); };
  color.addEventListener('input', paint);
  picker.addEventListener('input', () => { color.value = picker.value.toUpperCase(); paint(); });
  const td = number('td');
  const takeScan = scan => {
    color.value = scan.color;
    if (scan.td !== undefined) td.value = String(scan.td).replace('.', ',');
    paint();
    scanInfo.textContent = `Gemessen: ${scan.color}` + (scan.td === undefined ? '' : `, TD ${num(scan.td, 2)}`);
  };
  const material = h('select', { name: 'material_type', required: true }, h('option', { value: '' }, 'Bitte wählen'), state.materials.map(m => h('option', { value: m.abbr, title: m.name, selected: m.abbr === s.material_type }, m.abbr)));
  const defaults = { density: 'density', nozzle_min: 'min_print_temperature', nozzle_max: 'max_print_temperature', preheat: 'preheat_temperature', bed_min: 'min_bed_temperature', bed_max: 'max_bed_temperature' };
  let filled = {};
  material.addEventListener('change', () => {
    const d = state.materials.find(m => m.abbr === material.value)?.defaults ?? {};
    for (const [name, key] of Object.entries(defaults)) {
      const input = form.elements[name];
      // Only values that the material filled in before are replaced.
      if (input.value === '' || input.value === filled[name]) input.value = filled[name] = d[key] === undefined ? '' : String(d[key]).replace('.', ',');
    }
  });

  const empty = number('empty_spool'), reel = h('select', {}), reelName = h('input', { maxLength: 60, autocomplete: 'off', placeholder: 'Name, z. B. Prusament Karton 1 kg', 'aria-label': 'Name der Leerspule' });
  const keep = h('button', { type: 'button', className: 'link', onclick: () => { keepRow.hidden = false; keep.hidden = true; reelName.value ||= form.elements.brand.value.trim(); reelName.focus(); } }, 'Dieses Leergewicht für andere Rollen speichern');
  const keepNow = h('button', { type: 'button', onclick: act(async () => {
    const saved = await api('POST', 'reels', { name: reelName.value, weight: reelWeight(empty) });
    await load();
    showReels(saved.id);
    toast('Leerspule gespeichert');
  }) }, 'Leerspule speichern');
  const keepRow = h('div', { className: 'row', style: 'flex-wrap:nowrap' }, reelName, keepNow);
  reelName.addEventListener('keydown', e => { if (e.key === 'Enter') { e.preventDefault(); keepNow.click(); } });
  // Shows which stored empty spool has the weight in the field.
  const showReels = id => {
    const v = parse(empty.value), match = state.reels.find(r => r.id === id) ?? state.reels.find(r => r.weight === v);
    reel.replaceChildren(...reelOptions(state.reels.length ? 'Eigener Wert' : 'Noch keine gespeichert'));
    reel.value = match?.id ?? '';
    reel.disabled = !state.reels.length;
    keep.hidden = !!match || !(v > 0);
    keepRow.hidden = true;
  };
  empty.addEventListener('input', () => { showReels(); showFromScale(); });
  reel.addEventListener('change', () => { const r = state.reels.find(r => r.id === Number(reel.value)); if (r) empty.value = german(r.weight); showReels(r?.id); showFromScale(); });
  showReels();

  const fromScale = h('button', { type: 'button', onclick: act(async () => {
    const v = parse(empty.value), grams = state.scale.grams;
    if (!(v > 0)) { empty.focus(); throw new Error('Bitte zuerst das Leergewicht der Spule eintragen'); }
    if (grams - v < -20) throw new Error('Auf der Waage liegt weniger, als die leere Spule wiegt');
    form.elements.remaining.value = german(Math.round(Math.max(0, grams - v) * 10) / 10);
  }) });
  // A new roll takes the weight from the scale until somebody enters one. The value stays after the roll is gone.
  let gross, own = !isNew || (s.remaining ?? undefined) !== undefined, filledIn = '';
  const scaleInfo = h('p', { role: 'status' });
  const isFull = h('button', { type: 'button', onclick: () => { empty.value = german(Math.round(gross - parse(form.elements.nominal_weight.value))); showReels(); showFromScale(); } });
  const showFromScale = () => {
    const fresh = state.scale?.grams >= 20 && Date.now() - new Date(state.scale.at) < 60000;
    if (fresh && state.scale.stable) gross = state.scale.grams;
    fromScale.hidden = !own || !fresh;
    if (!fromScale.hidden) fromScale.textContent = `Restgewicht von der Waage (${num(state.scale.grams, 1)} g mit Spule)`;
    scaleInfo.hidden = own || gross === undefined && !fresh;
    isFull.hidden = true;
    if (own) return;
    const remaining = form.elements.remaining, v = parse(empty.value), net = gross - v;
    const value = v > 0 && net >= -20 ? german(Math.round(Math.max(0, net))) : '';
    if (remaining.value === filledIn) remaining.value = filledIn = value;
    scaleInfo.className = value ? '' : 'warn';
    if (gross === undefined) { scaleInfo.className = 'muted'; scaleInfo.textContent = 'Die Waage misst noch …'; }
    else if (value) scaleInfo.textContent = `Von der Waage: ${num(gross)} g mit Spule, davon ${value} g Filament.`;
    else if (v > 0) scaleInfo.textContent = `Auf der Waage liegen nur ${num(gross)} g, das ist weniger als die leere Spule wiegt.`;
    else {
      scaleInfo.textContent = `Auf der Waage: ${num(gross)} g mit Spule. Wähle oben die Leerspule oder trage ihr Leergewicht ein, dann wird das Restgewicht berechnet.`;
      const spool = Math.round(gross - parse(form.elements.nominal_weight.value));
      isFull.hidden = !(spool >= 20 && spool <= 700);
      isFull.textContent = `Rolle ist neu und voll: Leergewicht ${num(spool)} g übernehmen`;
    }
  };

  const save = async (e, thenWrite) => {
    if (!own && gross !== undefined && form.elements.remaining.value.trim() === '') { empty.focus(); throw new Error('Das Restgewicht fehlt noch. Trage das Leergewicht der Spule ein oder das Restgewicht von Hand.'); }
    const out = { ...s };
    for (const el of form.elements) {
      if (!el.name) continue;
      if (el.type === 'checkbox') out[el.name] = el.checked;
      else if (numbers.includes(el.name)) {
        const v = parse(el.value);
        if (Number.isNaN(v)) { el.closest('details')?.setAttribute('open', ''); el.focus(); throw new Error(`„${el.value}“ ist keine Zahl`); }
        if (v === undefined) delete out[el.name]; else out[el.name] = v;
      } else out[el.name] = el.value.trim();
    }
    if (out.color && !out.color.startsWith('#')) out.color = '#' + out.color;
    const saved = await api('POST', 'spools', out);
    await load();
    if (thenWrite) { await showSpool(saved.id); await writeTag(byId(saved.id)); } else { await showSpool(saved.id); toast('Rolle gespeichert'); }
  };
  const form = h('form', { noValidate: true, onsubmit: act(e => save(e, e.submitter?.value === 'write')) },
    h('div', { className: 'row' }, icon, h('div', {}, h('h2', { id: 'dialog-title' }, isNew ? 'Neue Rolle' : `Rolle ${s.id} bearbeiten`), note && h('p', { className: 'muted' }, note))),
    h('div', { className: 'grid' },
      field('Material', material, 'w2'),
      field('Hersteller', text('brand', { list: 'brands', maxLength: 31 }), 'w2'), h('datalist', { id: 'brands' }, brands.map(b => h('option', { value: b }))),
      field('Bezeichnung', text('material_name', { placeholder: 'z. B. Galaxy Black', maxLength: 63 }), 'w2'),
      h('div', { className: 'w3' }, h('label', { htmlFor: 'color' }, h('span', {}, 'Farbe')), h('div', { className: 'row', style: 'flex-wrap:nowrap' }, Object.assign(color, { id: 'color' }), picker)),
      field('TD-Wert', td, 'w3'),
      h('p', { className: 'w6 small muted' }, state.scanner.connected ? 'Schiebe das Filament in den Farbscanner. Farbe und TD-Wert werden dann eingetragen. ' : 'Ein angeschlossener Farbscanner trägt Farbe und TD-Wert automatisch ein. ', scanInfo),
      state.station.connected && state.station.info.color && h('div', { className: 'w6' }, h('button', { type: 'button', onclick: act(async () => { await api('POST', 'station/color'); }, 'Messe …') }, 'Farbe mit der Station messen')),
      field('Nenngewicht in g', number('nominal_weight', isNew && s.nominal_weight === undefined ? { value: '1000' } : {}), 'w2'),
      field('Restgewicht in g', number('remaining', { placeholder: 'voll' }), 'w2'),
      field('Lagerort (kurz)', text('location', { maxLength: 8 }), 'w2'),
      field('Gespeicherte Leerspule', reel, 'w4'), field('Leergewicht Spule in g', empty, 'w2'),
      h('div', { className: 'w6', style: 'min-height:24px' }, keep, keepRow),
      h('div', { className: 'w6' }, scaleInfo, h('div', { className: 'row' }, isFull, fromScale)),
      field('Notizen', text('notes'), 'w6')),
    h('details', {}, h('summary', {}, 'Temperaturen und weitere Daten'),
      h('div', { className: 'grid' },
        field('Düse min. °C', number('nozzle_min'), 'w2'), field('Düse max. °C', number('nozzle_max'), 'w2'), field('Vorheizen °C', number('preheat'), 'w2'),
        field('Bett min. °C', number('bed_min'), 'w2'), field('Bett max. °C', number('bed_max'), 'w2'), field('Dichte g/cm³', number('density'), 'w2'),
        field('Durchmesser mm', number('diameter', isNew && s.diameter === undefined ? { value: '1,75' } : {}), 'w2'), field('Gemessenes Vollgewicht in g', number('full_weight'), 'w2'), field('PrusaSlicer-Profil', text('slicer_preset', { placeholder: 'automatisch' }), 'w2'),
        h('label', { className: 'check w6' }, h('input', { type: 'checkbox', name: 'archived', checked: !!s.archived }), h('span', {}, 'Archiviert (leer oder nicht mehr da)')))),
    h('div', { className: 'bar' },
      h('button', { className: 'primary', type: 'submit', value: 'save' }, 'Speichern'),
      !s.uid && h('button', { type: 'submit', value: 'write' }, 'Speichern und Tag schreiben'),
      !isNew && h('button', { type: 'button', className: 'danger', onclick: () => removeSpool(s) }, 'Löschen'),
      h('span', { className: 'push' }), closeButton('Abbrechen')));
  openDialog(form);
  onScan = takeScan;
  form.elements.remaining.addEventListener('input', e => { own = e.target.value.trim() !== ''; filledIn = ''; showFromScale(); });
  form.elements.nominal_weight.addEventListener('input', showFromScale);
  onScale = showFromScale;
  showFromScale();
  material.focus();
}

// Empty spools with a known weight. The list helps to fill in the weight of a roll.
const sortedReels = () => [...state.reels].sort((a, b) => a.name.localeCompare(b.name, 'de', { numeric: true }));
const reelOptions = first => [h('option', { value: '' }, first), ...sortedReels().map(r => h('option', { value: r.id }, `${r.name} (${num(r.weight, 1)} g)`))];
const german = v => String(v).replace('.', ',');

function reelWeight(input) {
  const v = parse(input.value);
  if (!(v > 0)) { input.focus(); throw new Error('Bitte das Leergewicht in Gramm eingeben'); }
  return v;
}

function editReels(reel = {}) {
  const name = h('input', { value: reel.name ?? '', maxLength: 60, autocomplete: 'off', placeholder: 'z. B. Prusament Karton 1 kg' });
  const weight = h('input', { value: reel.weight === undefined ? '' : german(reel.weight), inputMode: 'decimal', autocomplete: 'off' });
  const take = h('button', { type: 'button', onclick: () => { weight.value = german(state.scale.grams); } });
  const showScale = () => {
    take.hidden = !(state.scale && Date.now() - new Date(state.scale.at) < 60000);
    if (!take.hidden) take.textContent = `Von der Waage übernehmen (${num(state.scale.grams, 1)} g)`;
  };
  openDialog(h('form', { noValidate: true, onsubmit: act(async () => {
    if (!name.value.trim()) { name.focus(); throw new Error('Bitte einen Namen eingeben'); }
    await api('POST', 'reels', { id: reel.id, name: name.value, weight: reelWeight(weight) });
    await load();
    editReels();
    toast('Leerspule gespeichert');
  }) }, h('h2', { id: 'dialog-title' }, 'Leerspulen'),
    h('p', { className: 'muted' }, 'Hier gespeicherte Leergewichte kannst du beim Anlegen, Bearbeiten und Wiegen einer Rolle auswählen. Rollen, die schon ein Leergewicht haben, ändern sich dadurch nicht.'),
    state.reels.length > 0 && h('div', { className: 'reels' }, sortedReels().map(r => [h('span', {}, r.name), h('span', { className: 'amount' }, `${num(r.weight, 1)} g`),
      h('button', { type: 'button', 'aria-label': `${r.name} ändern`, onclick: () => editReels(r) }, 'Ändern'),
      h('button', { type: 'button', className: 'danger', 'aria-label': `${r.name} löschen`, onclick: act(async () => { await api('DELETE', 'reels/' + r.id); await load(); editReels(); toast(`„${r.name}“ gelöscht`); }) }, 'Löschen')])),
    h('h3', {}, reel.id ? `„${reel.name}“ ändern` : 'Neue Leerspule'),
    h('div', { className: 'grid' }, field('Name', name, 'w4'), field('Leergewicht in g', weight, 'w2')),
    h('div', {}, take),
    h('div', { className: 'bar' }, h('button', { className: 'primary', type: 'submit' }, 'Speichern'), reel.id && h('button', { type: 'button', onclick: () => editReels() }, 'Abbrechen'), h('span', { className: 'push' }), closeButton())));
  onScale = showScale;
  showScale();
  name.focus();
}

function removeSpool(s) {
  confirmDialog('Rolle löschen?', `${label(s)} (Nr. ${s.id}) wird mit dem Gewichtsverlauf gelöscht. Der Tag selbst bleibt unverändert.`, 'Endgültig löschen', async () => {
    await api('DELETE', 'spools/' + s.id);
    dialog.close();
    await load();
    toast('Rolle gelöscht');
  }, () => editSpool(s));
}

function confirmDialog(title, text, yes, action, back, extra) {
  openDialog(h('div', { className: 'body' }, h('h2', { id: 'dialog-title' }, title), h('p', {}, text), extra,
    h('div', { className: 'bar' }, h('button', { className: 'primary', onclick: act(action, 'Bitte warten …') }, yes), h('button', { onclick: back }, 'Zurück'))));
}

function weigh(s) {
  const empty = s.empty_spool !== undefined;
  const reel = h('select', {}, reelOptions('Bitte wählen'));
  const gross = h('input', { inputMode: 'decimal', id: 'w', autocomplete: 'off' });
  const mode = h('select', {}, h('option', { value: 'gross', disabled: !empty, selected: empty }, 'mit Spule gewogen'), h('option', { value: 'net', selected: !empty }, 'nur Filament'));
  reel.addEventListener('change', () => { mode.options[0].disabled = !reel.value; mode.value = reel.value ? 'gross' : 'net'; });
  const scaleText = h('p', { className: 'muted', role: 'status' });
  let source = 'hand';
  const onStation = s.uid && stationReads() && state.station.info.uid === s.uid;
  const writeToo = h('input', { type: 'checkbox', checked: true });
  gross.addEventListener('input', () => { source = 'hand'; });
  const take = h('button', { type: 'button', onclick: () => { gross.value = String(state.scale.grams).replace('.', ','); if (empty || reel.value) mode.value = 'gross'; source = 'scale'; } }, 'Von der Waage übernehmen');
  const showScale = () => {
    const fresh = state.scale && Date.now() - new Date(state.scale.at) < 60000;
    take.hidden = !fresh;
    scaleText.textContent = fresh ? `Waage: ${num(state.scale.grams, 1)} g${state.scale.stable ? '' : ' (noch unruhig)'}` : 'Keine Waage verbunden. Du kannst das Gewicht von Hand eingeben.';
  };
  openDialog(h('form', { onsubmit: act(async () => {
    const v = parse(gross.value);
    if (v === undefined || Number.isNaN(v)) { gross.focus(); throw new Error('Bitte ein Gewicht eingeben'); }
    await api('POST', `spools/${s.id}/weight`, { [mode.value]: v, source, empty_spool: state.reels.find(r => r.id === Number(reel.value))?.weight });
    await load();
    if (onStation && writeToo.checked) return writeTag(byId(s.id), { keep: true });
    await showSpool(s.id);
    toast('Gewicht gespeichert');
  }) }, h('h2', { id: 'dialog-title' }, 'Gewicht eintragen'), h('p', { className: 'muted' }, label(s)),
    h('div', { className: 'grid' }, field('Gewicht in g', gross, 'w3'), field('Gemessen', mode, 'w3')),
    empty ? h('p', { className: 'muted small' }, `Das Leergewicht der Spule (${num(s.empty_spool, 1)} g) wird abgezogen.`)
      : state.reels.length ? [h('p', { className: 'small' }, 'Für „mit Spule gewogen“ die passende Leerspule wählen. Ihr Gewicht wird abgezogen und bei der Rolle gespeichert.'), field('Gespeicherte Leerspule', reel)]
        : h('p', { className: 'warn small' }, 'Für „mit Spule gewogen“ fehlt das Leergewicht der Spule. Trage es unter „Bearbeiten“ ein oder speichere es unter „Rollen“, „Leerspulen“.'),
    h('div', { className: 'row' }, scaleText, take),
    onStation && h('label', { className: 'check' }, writeToo, h('span', {}, 'Auch auf den Tag schreiben, der auf der Station liegt')),
    h('div', { className: 'bar' }, h('button', { className: 'primary', type: 'submit' }, 'Speichern'), h('button', { type: 'button', onclick: () => showSpool(s.id) }, 'Zurück'))));
  onScale = showScale;
  showScale();
  gross.focus();
}

// --- tags ------------------------------------------------------------------------------------

async function readTag() {
  const t = await api('POST', 'tag/read');
  if (t.spool) {
    const same = t.remaining === undefined || t.spool.tag_outdated || Math.abs(t.remaining - (t.spool.remaining ?? 0)) < 1;
    if (same) return showSpool(t.spool.id);
    // A printer can have updated the weight on the tag.
    return confirmDialog('Anderes Gewicht auf dem Tag', `${label(t.spool)}: Auf dem Tag stehen noch ${num(t.remaining, 1)} g, hier sind es ${num(t.spool.remaining, 1)} g.`, 'Wert vom Tag übernehmen', async () => {
      await api('POST', 'spools', { ...t.spool, remaining: t.remaining, tag_outdated: false });
      await load();
      await showSpool(t.spool.id);
    }, () => showSpool(t.spool.id));
  }
  if (t.openprinttag) {
    const { consumed_weight, ...d } = t.data;
    return editSpool({ ...d, uid: t.uid, remaining: t.remaining }, `Vom Tag ${t.uid} gelesen. Prüfe die Angaben und speichere die Rolle.`);
  }
  openDialog(h('div', { className: 'body', 'data-blank': !t.problem }, h('h2', { id: 'dialog-title' }, t.problem ? 'Tag nicht lesbar' : 'Leerer Tag'),
    h('p', {}, t.problem ? `Die Daten auf dem Tag sind beschädigt: ${t.problem}` : 'Der Tag funktioniert, enthält aber noch keine OpenPrintTag-Daten. Öffne eine Rolle und wähle „Tag schreiben“.' + (state.station.connected && state.station.info.color ? ' Oder lege eine neue an: Der Knopf an der Station misst dabei gleich die Farbe.' : '')),
    h('dl', { className: 'facts' }, h('dt', {}, 'UID'), h('dd', {}, h('code', {}, t.uid)), h('dt', {}, 'Speicher'), h('dd', {}, `${t.size} Byte`), t.size < 200 && [h('dt', {}, 'Hinweis'), h('dd', { className: 'warn' }, 'Der Tag ist klein. Passt beim Schreiben nicht alles darauf, wählst du die Angaben aus.')]),
    h('div', { className: 'bar' }, h('button', { className: 'primary', onclick: () => editSpool({}) }, 'Neue Rolle anlegen'), !t.empty && h('button', { className: 'danger', onclick: act(() => eraseTag(), 'Lese Tag …') }, 'Tag löschen'), closeButton())));
  passive = true;
}

async function eraseTag() {
  const t = await api('POST', 'tag/read');
  if (t.empty && !t.spool) {
    if (dialog.open) dialog.close();
    return toast('Der Tag ist schon leer.');
  }
  const d = t.data ?? {}, name = [d.brand, d.material_type, d.material_name].filter(Boolean).join(' ');
  const what = t.spool ? `Der Tag gehört zu Rolle ${t.spool.id} (${label(t.spool)}). Die Rolle bleibt im Programm erhalten, hat danach aber keinen Tag mehr.`
    : name ? `Auf dem Tag steht „${name}“. Hier gehört er zu keiner Rolle, die Angaben gehen also verloren.`
      : 'Auf dem Tag stehen Daten, die das Programm nicht zuordnen kann.';
  confirmDialog('Tag löschen?', `${what} Das Löschen lässt sich nicht rückgängig machen.`, 'Tag löschen', async () => {
    await api('POST', 'tag/erase', { uid: t.uid });
    await load();
    dialog.close();
    toast('Tag gelöscht und geprüft. Er ist jetzt leer.');
  }, () => dialog.close(), h('p', { className: 'muted small' }, 'Tag: ', h('code', {}, t.uid)));
}

// more holds what the user decided so far: uid, replace, fields, keep.
async function writeTag(s, more = {}) {
  try {
    const t = await api('POST', 'tag/write', { spool_id: s.id, ...more });
    if (t.choose) return chooseFields(s, t, more);
    await load();
    await showSpool(s.id);
    toast('Tag geschrieben und geprüft.' + (t.dropped?.length ? ` Nicht auf dem Tag: ${t.dropped.join(', ')}.` : ''));
  } catch (err) {
    if (!/^E0/.test(err.code ?? '')) throw err;
    const box = h('input', { type: 'checkbox' });
    confirmDialog('Tag überschreiben?', `${err.message} Soll er mit „${label(s)}“ beschrieben werden?`, 'Überschreiben', () => writeTag(s, { ...more, uid: err.code, replace: box.checked }), () => showSpool(s.id),
      h('label', { className: 'check' }, box, h('span', {}, 'Alle alten Daten auf dem Tag löschen')));
  }
}

// The tag is too small for everything, so the user picks what goes on it.
function chooseFields(s, t, more) {
  const { fields, free, free_aux: freeAux, kept } = t.choose;
  const sum = h('p', { role: 'status' });
  const write = h('button', { className: 'primary', type: 'submit' }, 'Tag schreiben');
  const rows = fields.map(f => ({ f, box: h('input', { type: 'checkbox', checked: f.selected, disabled: f.required, onchange: () => show() }) }));
  const used = aux => rows.reduce((n, r) => n + (r.f.aux === aux && r.box.checked ? r.f.bytes : 0), 0);
  const show = () => {
    const left = free - used(false), leftAux = freeAux - used(true), over = -Math.min(left, 0) - Math.min(leftAux, 0);
    sum.className = over ? 'warn' : 'muted';
    sum.textContent = over ? `${over} Byte zu viel. Wähle etwas ab.` : `Noch ${left} von ${free} Byte frei.`;
    write.disabled = over > 0;
  };
  const list = required => h('div', { className: 'choices' }, rows.filter(r => r.f.required === required).map(({ f, box }) =>
    h('label', { className: 'check' }, box, h('span', {}, f.name), h('small', { className: 'muted' }, f.aux ? 'eigener Bereich' : `${f.bytes} Byte`))));
  openDialog(h('form', { onsubmit: act(() => writeTag(s, { ...more, keep: false, fields: rows.filter(r => r.box.checked).map(r => r.f.id) }), 'Schreibe Tag …') },
    h('h2', { id: 'dialog-title' }, 'Was soll auf den Tag?'),
    h('p', {}, `Der Tag hat nur ${t.size} Byte, nicht alle Angaben passen darauf. Was du weglässt, bleibt hier im Programm gespeichert.`),
    kept > 0 && h('p', { className: 'small muted' }, `${kept} Byte belegen Daten eines anderen Programms, sie bleiben erhalten.`),
    h('h3', {}, 'Notwendig'), list(true),
    rows.some(r => !r.f.required) && [h('h3', {}, 'Zur Auswahl'), list(false)],
    h('div', { className: 'bar' }, write, h('button', { type: 'button', onclick: () => showSpool(s.id) }, 'Zurück'), sum)));
  show();
}

// --- printer ---------------------------------------------------------------------------------

// An option with the color in front of the text. Browsers that cannot style lists show the text only.
const spoolOption = (s, selected) => h('option', { value: s.id, selected },
  h('span', { className: 'dot' + (rgb(s.color) ? '' : ' none'), style: rgb(s.color) ? '--c:' + rgb(s.color) : '', 'aria-hidden': 'true' }), h('span', {}, `${s.id}: ${label(s)}`));

function printerPage() {
  const free = state.spools.filter(s => !s.archived);
  return [
    h('div', { className: 'row' }, h('h2', {}, 'Druckköpfe'), h('button', { className: 'link push', onclick: () => { view = 'settings'; settingsTab = 'printer'; render(); } }, 'Anzahl ändern')),
    h('div', { className: 'tools' }, state.tools.map(t => {
      const s = byId(t.spool_id);
      return h('div', { className: 'tool' },
        h('div', { className: 'row' }, spoolIcon(s?.color), h('div', {}, h('b', {}, `Druckkopf ${t.index}`), h('p', { className: 'small muted' }, s ? `${num(s.remaining)} g übrig${t.source === 'reader' ? ' · vom Reader erkannt' : ''}` : t.uid ? 'Unbekannter Tag' : 'Leer'))),
        t.uid && !s && h('code', { className: 'warn' }, t.uid),
        h('select', { className: 'rich', 'aria-label': `Rolle für Druckkopf ${t.index}`, onchange: async e => {
          e.target.blur();
          try { await api('PUT', 'tools/' + t.index, { spool_id: Number(e.target.value) }); } catch (err) { toast(err.message); }
          await load();
          // The list gives the focus back when it closes, and a field with focus is not drawn again.
          if (document.activeElement === e.target) { e.target.blur(); render(); }
        } }, h('button', {}, document.createElement('selectedcontent')), h('option', { value: 0 }, 'Keine Rolle'), free.map(x => spoolOption(x, x.id === t.spool_id)), s?.archived && spoolOption(s, true)));
    })),
    h('section', { className: 'panel' }, h('div', {}, h('h3', {}, 'Material an PrusaSlicer übertragen'),
      h('p', { className: 'muted' }, 'Wählt für jeden belegten Druckkopf das passende Filamentprofil im geöffneten PrusaSlicer. Das braucht PrusaSlicer 3.0 (ab beta1) mit eingeschaltetem MCP-Server.')),
      h('div', { className: 'row' }, h('button', { className: 'primary', onclick: act(planSlicer, 'Frage PrusaSlicer …') }, 'Profile abgleichen'))),
    h('section', { className: 'panel' }, h('div', {}, h('h3', {}, 'Reicht das Filament?'),
      h('p', { className: 'muted' }, 'Vergleicht den Verbrauch eines Drucks mit den Rollen in den Druckköpfen. Ein vorgemerkter Druck lässt sich danach mit einem Klick abziehen.')),
      h('div', { className: 'row' },
        h('button', { className: 'primary', onclick: act(() => checkPrint(null), 'PrusaSlicer rechnet …') }, 'Mit PrusaSlicer prüfen'),
        fileButton('G-Code-Datei prüfen', '.gcode,.bgcode', checkPrint)),
      h('p', { className: 'small muted' }, 'Mit PrusaSlicer geht das ab 3.0 beta1 mit eingeschaltetem MCP-Server. Geprüft wird das ausgewählte Druckbett. Sonst exportiere den G-Code und wähle die Datei hier aus.'),
      state.prints.length > 0 && h('div', { className: 'prints' }, h('h4', {}, 'Vorgemerkte Drucke'), state.prints.map(p => h('div', { className: 'row' },
        h('div', {}, h('b', {}, p.name || 'Druck'), h('p', { className: 'small muted' }, `${new Date(p.created).toLocaleString('de-DE', { dateStyle: 'short', timeStyle: 'short' })}, ${num(p.rows.reduce((n, r) => n + r.grams, 0), 1)} g`)),
        h('button', { className: 'push', onclick: () => deductPrint(p) }, 'Gedruckt, abziehen'),
        h('button', { onclick: act(async () => { await api('DELETE', 'prints/' + p.id); await load(); toast('Druck verworfen, nichts abgezogen.'); }) }, 'Verwerfen'))))),
    h('section', { className: 'panel', ondragover: e => { e.preventDefault(); e.currentTarget.classList.add('drop'); }, ondragleave: e => e.currentTarget.classList.remove('drop'), ondrop: e => {
      e.preventDefault();
      e.currentTarget.classList.remove('drop');
      if (e.dataTransfer.files.length > 1) toast('Bitte immer nur ein Modell auf einmal.');
      else if (e.dataTransfer.files.length) openModel(e.dataTransfer.files[0]).catch(err => toast(err.message));
    } }, h('div', {}, h('h3', {}, 'Modell mit diesen Farben öffnen'),
      h('p', { className: 'muted' }, 'Wähle eine STL-Datei aus oder ziehe sie hierher. Sie kommt mit den Farben deiner Rollen in ein neues Projekt in PrusaSlicer.')),
      h('div', { className: 'row' },
        fileButton('Modell auswählen', '.stl,.obj,.step,.stp,.3mf', openModel, 'primary'),
        h('button', { onclick: act(() => openModel(null), 'Öffne …') }, 'Leeres Projekt öffnen'),
        fileButton('Farben in vorhandenes Projekt schreiben', '.3mf,.ini', recolor)),
      h('p', { className: 'small muted' }, 'Direkt geht das mit PrusaSlicer 3.0 ab beta1, geöffnet und mit eingeschaltetem MCP-Server. Sonst braucht der Filament-Manager einmal eine Vorlage, also irgendein Projekt, das du mit deinem Drucker gespeichert hast. ', state.settings.template_name ? `Vorlage: ${state.settings.template_name}. ` : '',
        fileButton(state.settings.template_name ? 'Andere Vorlage wählen' : 'Vorlage wählen', '.3mf', async f => { await upload('slicer/template?name=' + encodeURIComponent(f.name), f); await load(); toast('Vorlage gespeichert'); }, 'link'))),
  ];
}

function fileButton(text, accept, fn, className = '') {
  const input = h('input', { type: 'file', accept, hidden: true, onchange: async () => {
    const f = input.files[0];
    input.value = '';
    if (!f) return;
    try { await fn(f); } catch (err) { toast(err.message); }
  } });
  return [h('button', { type: 'button', className, onclick: () => input.click() }, text), input];
}

async function upload(path, file) {
  const r = await fetch('/api/' + path, { method: 'POST', headers: { 'Content-Type': 'application/octet-stream' }, body: file });
  if (!r.ok) throw new Error((await r.json()).error);
  return r;
}

async function checkPrint(file) {
  if (file) toast(`Lese ${file.name} …`);
  const p = await (await upload('prints/check' + (file ? '?name=' + encodeURIComponent(file.name) : ''), file)).json();
  const known = p.rows.filter(r => r.spool_id);
  const short = p.rows.filter(r => r.after !== null && r.after < 0);
  const unknown = p.rows.filter(r => r.after === null);
  toastBox.classList.remove('on');
  openDialog(h('div', { className: 'body' }, h('h2', { id: 'dialog-title' }, short.length ? 'Das Filament reicht nicht' : unknown.length ? 'Nicht alles lässt sich prüfen' : 'Das Filament reicht'),
    p.name && h('p', { className: 'muted' }, p.name),
    h('div', { className: 'plan needs' }, p.rows.map(r => {
      const s = byId(r.spool_id);
      const bad = r.after !== null && r.after < 0;
      return [h('b', {}, r.tool), spoolIcon(s?.color), h('div', {}, s ? label(s) : 'Keine Rolle zugeordnet', h('p', { className: 'small muted' },
        `Braucht ${num(r.grams, 1)} g`, r.remaining !== null && `, vorhanden ${num(r.remaining, 1)} g`, r.noted > 0 && `, davon ${num(r.noted, 1)} g vorgemerkt`)),
      h('b', { className: r.after === null || bad ? 'warn' : '' }, r.after !== null ? bad ? `${num(-r.after, 1)} g fehlen` : `${num(r.after, 1)} g bleiben` : s ? 'Gewicht unbekannt' : '')];
    })),
    h('div', { className: 'bar' }, h('button', { className: 'primary', disabled: !known.length, onclick: act(async () => {
      await api('POST', 'prints', { name: p.name, rows: known.map(r => ({ tool: r.tool, spool_id: r.spool_id, grams: r.grams })) });
      dialog.close();
      await load();
      toast('Vorgemerkt. Zieh den Druck ab, wenn er fertig ist.');
    }) }, 'Druck vormerken'), closeButton())));
}

function deductPrint(p) {
  const spools = [...new Set(p.rows.map(r => r.spool_id))].map(id => {
    const rows = p.rows.filter(r => r.spool_id === id), s = byId(id), grams = rows.reduce((n, r) => n + r.grams, 0);
    const possible = s && s.remaining !== null;
    return { id, box: h('input', { type: 'checkbox', checked: possible && !rows[0].weighed, disabled: !possible, 'aria-label': 'Abziehen' }), s, text: !s ? 'Die Rolle gibt es nicht mehr.' : !possible ? 'Das Restgewicht ist unbekannt.' : `${num(grams, 1)} g abziehen, dann bleiben ${num(Math.max(0, s.remaining - grams), 1)} g.`, weighed: rows[0].weighed && possible };
  });
  openDialog(h('div', { className: 'body' }, h('h2', { id: 'dialog-title' }, 'Verbrauch abziehen'), h('p', { className: 'muted' }, p.name || 'Druck'),
    h('div', { className: 'plan deduct' }, spools.map(x => [x.box, spoolIcon(x.s?.color), h('div', {}, x.s ? label(x.s) : 'Gelöschte Rolle', h('p', { className: 'small muted' }, x.text),
      x.weighed && h('p', { className: 'small warn' }, 'Das Gewicht wurde seit dem Vormerken geändert. Hake die Rolle nur an, wenn der Druck darin noch nicht enthalten ist.'))])),
    h('p', { className: 'small muted' }, 'Bei einem abgebrochenen Druck stimmt der Verbrauch nicht. Wiege die Rollen dann lieber und verwirf den Druck.'),
    h('div', { className: 'bar' }, h('button', { className: 'primary', onclick: act(async () => {
      const ids = spools.filter(x => x.box.checked).map(x => x.id);
      if (!ids.length) throw new Error('Es ist keine Rolle ausgewählt. Zum Entfernen des Drucks gibt es „Verwerfen“.');
      await api('POST', `prints/${p.id}/deduct`, { spools: ids });
      dialog.close();
      await load();
      toast('Verbrauch abgezogen');
    }) }, 'Abziehen'), closeButton('Abbrechen'))));
}

async function openModel(file) {
  if (file) toast(`Übergebe ${file.name} …`);
  const r = await (await upload('slicer/open?name=' + encodeURIComponent(file?.name || ''), file)).json();
  if (r.mode === 'loaded') toast(file ? 'Das Modell ist mit deinen Farben in PrusaSlicer geöffnet.' : 'In PrusaSlicer ist ein neues Projekt mit deinen Farben geöffnet.');
  else if (r.mode === 'opened') toast('PrusaSlicer öffnet das Projekt mit deinen Farben.');
  else openDialog(h('div', { className: 'body' }, h('h2', { id: 'dialog-title' }, 'Projekt in PrusaSlicer ziehen'),
    h('p', {}, 'Im Explorer ist diese Datei markiert: ', h('b', {}, r.name)),
    h('p', {}, `Ziehe sie in das Fenster von PrusaSlicer. ${file ? 'Modell, Drucker und Farben sind' : 'Drucker und Farben sind'} schon enthalten.`),
    h('p', { className: 'small muted' }, 'PrusaSlicer 3.0 öffnet Projekte nicht per Doppelklick. Mit eingeschaltetem MCP-Server (ab beta1) entfällt dieser Schritt.'),
    h('div', { className: 'bar' }, closeButton('Schließen'))));
}

async function recolor(file) {
  const blob = await (await upload('slicer/colors', file)).blob();
  const a = h('a', { href: URL.createObjectURL(blob), download: file.name.replace(/(\.[^.]+)$/, ' (Farben)$1') });
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 60000);
  toast('Eine Kopie mit den Farben liegt im Download-Ordner. Das Original ist unverändert.');
}

async function planSlicer() {
  const p = await api('GET', 'slicer/plan');
  if (p.slots.length === 0) throw new Error('Noch ist keinem Druckkopf eine Rolle zugeordnet.');
  const rows = p.slots.map(slot => {
    const s = byId(slot.spool_id);
    const select = h('select', { 'aria-label': `Profil für Druckkopf ${slot.slot + 1}` }, h('option', { value: '' }, 'Nicht ändern'), slot.presets.map(x => h('option', { value: x.id, selected: x.id === slot.proposed }, x.name)));
    return { slot, select, cells: [h('b', {}, slot.slot + 1), spoolIcon(s.color), h('div', {}, label(s), h('p', { className: 'small muted' }, `Jetzt: ${slot.current}`)), select] };
  });
  const missing = state.tools.filter(t => t.spool_id && t.index > p.slot_count).map(t => t.index);
  openDialog(h('div', { className: 'body' }, h('h2', { id: 'dialog-title' }, 'Filamentprofile übertragen'), h('p', { className: 'muted' }, `${p.printer}, PrusaSlicer ${p.version}`),
    missing.length > 0 && h('p', { className: 'warn' }, `Der Drucker in PrusaSlicer hat nur ${p.slot_count} Plätze. Druckkopf ${missing.join(', ')} fehlt dort.`),
    h('div', { className: 'plan' }, rows.map(r => r.cells)),
    h('div', { className: 'bar' }, h('button', { className: 'primary', onclick: act(async () => {
      const slots = rows.filter(r => r.select.value).map(r => ({ slot: r.slot.slot, spool_id: r.slot.spool_id, id: r.select.value, name: r.select.selectedOptions[0].textContent }));
      if (!slots.length) throw new Error('Es ist kein Profil ausgewählt.');
      const failed = (await api('POST', 'slicer/apply', { slots })).filter(x => x.error);
      if (failed.length) throw new Error(failed.map(f => `Druckkopf ${f.slot + 1}: ${f.error}`).join(' '));
      dialog.close();
      toast('Profile in PrusaSlicer ausgewählt');
    }, 'Übertrage …') }, 'Übertragen'), closeButton('Abbrechen'))));
}

// --- settings --------------------------------------------------------------------------------

function settingsPage() {
  const st = state.settings;
  const text = (name, props = {}) => h('input', { name, value: st[name] ?? '', autocomplete: 'off', spellcheck: false, ...props });
  const check = (name, title) => h('label', { className: 'check' }, h('input', { type: 'checkbox', name, checked: st[name] }), h('span', {}, title));
  const rowOf = (id, title, input) => [h('label', { htmlFor: id }, title), Object.assign(input, { id })];
  const pm3 = h('div', { className: 'setting' },
    rowOf('s-client', 'Pfad zu proxmark3.exe', text('proxmark_client', { placeholder: 'C:\\proxmark3\\client\\proxmark3.exe' })),
    rowOf('s-port', 'COM-Port', text('proxmark_port', { placeholder: 'automatisch' })));
  const sim = h('p', { className: 'muted' }, 'Zum Ausprobieren ohne Gerät. ', h('button', { type: 'button', className: 'link', onclick: act(async () => { await api('POST', 'tag/simulate'); toast('Ein neuer leerer Tag liegt auf dem simulierten Reader.'); }) }, 'Neuen leeren Tag auflegen'), ' ', h('button', { type: 'button', className: 'link', onclick: act(async () => { await api('POST', 'tag/simulate?size=112'); toast('Ein kleiner leerer Tag mit 112 Byte liegt auf dem simulierten Reader.'); }) }, 'Kleinen Tag auflegen'));
  const none = h('p', { className: 'muted' }, 'Tags werden nur auf der Filament-Station gelesen und geschrieben. Ist sie nicht verbunden, geht beides nicht.');
  const reader = h('select', { name: 'reader' }, [['pcsc', 'USB-Reader (PC/SC, ohne Zusatzsoftware)'], ['proxmark', 'Proxmark3 (braucht den Iceman-Client)'], ['simulator', 'Simulator zum Ausprobieren'], ['none', 'Keiner, nur die Filament-Station verwenden']].map(([v, t]) => h('option', { value: v, selected: v === st.reader }, t)));
  const pcscList = h('select', { name: 'pcsc_reader' }), pcscInfo = h('p', { className: 'small muted', role: 'status' });
  const findReaders = async () => {
    const found = await api('GET', 'readers'), chosen = pcscList.value || st.pcsc_reader;
    pcscList.replaceChildren(h('option', { value: '' }, 'Automatisch'), ...[...new Set([...found, chosen])].filter(Boolean).map(n => h('option', { value: n, selected: n === chosen }, n)));
    pcscInfo.replaceChildren(found.length ? `Gefunden: ${found.join(', ')}. ` : 'Kein Reader gefunden. ', 'Der Reader muss NFC-V (ISO 15693) können, zum Beispiel der ACR1552U.');
  };
  pcscList.append(h('option', { value: st.pcsc_reader ?? '' }, st.pcsc_reader || 'Automatisch'));
  const pcsc = h('div', { style: 'display:grid;gap:10px' }, h('div', { className: 'setting' }, rowOf('s-pcsc', 'Reader', pcscList)), pcscInfo,
    h('div', {}, h('button', { type: 'button', onclick: act(findReaders) }, 'Neu suchen')));
  findReaders().catch(err => toast(err.message));
  const stationPorts = h('select', { name: 'station_port' }, h('option', { value: st.station_port }, st.station_port || 'Automatisch'));
  api('GET', 'station/ports').then(list => stationPorts.replaceChildren(h('option', { value: '' }, 'Automatisch (nur Boards mit eigenem USB)'),
    ...list.map(p => h('option', { value: p.name, selected: p.name === st.station_port }, p.product && !p.product.includes(p.name) ? `${p.name} (${p.product})` : p.product || p.name)),
    ...(st.station_port && !list.some(p => p.name === st.station_port) ? [h('option', { value: st.station_port, selected: true }, `${st.station_port} (nicht angeschlossen)`)] : []))).catch(err => toast(err.message));
  const showReader = () => { pcsc.hidden = reader.value !== 'pcsc'; pm3.hidden = reader.value !== 'proxmark'; sim.hidden = reader.value !== 'simulator'; none.hidden = reader.value !== 'none'; };
  reader.addEventListener('change', showReader);
  showReader();
  const tab = (id, ...content) => h('div', { className: 'stack', 'data-tab': id, role: 'tabpanel', 'aria-labelledby': 'tab-' + id }, content);
  const form = h('form', { className: 'stack', id: 'settings', oninput: () => setDirty(true), onsubmit: act(async () => {
    const out = {};
    for (const el of form.elements) if (el.name) out[el.name] = el.type === 'checkbox' ? el.checked : el.name === 'tool_count' ? Number(el.value) : el.value.trim();
    await api('PUT', 'settings', out);
    setDirty(false);
    document.activeElement.blur();
    await load();
    toast('Einstellungen gespeichert');
  }) },
    tab('station', h('section', { className: 'panel' }, h('h3', {}, 'Filament-Station verbinden'), check('station', 'Selbstgebaute Station automatisch verbinden'), check('station_tags', 'Tags auf der Station lesen und schreiben, solange sie verbunden ist'),
      h('div', { className: 'setting' }, rowOf('s-station', 'COM-Port', stationPorts)), h('p', { className: 'small muted' }, 'Boards mit CH340 oder CP2102 musst du hier einmal auswählen. Drucker nutzen dieselben Chips, deshalb probiert das Programm fremde Anschlüsse nicht selbst aus.'))),
    tab('readers', h('section', { className: 'panel' }, h('h3', {}, 'Anderer RFID-Reader am PC'), st.reader !== 'none' && stationReads() && h('p', { className: 'small muted' }, 'Wird gerade nicht benutzt, weil die Station verbunden ist.'), h('div', { className: 'setting' }, rowOf('s-reader', 'Anschluss', reader)), pcsc, pm3, sim, none),
    h('section', { className: 'panel' }, h('h3', {}, 'Farbscanner'), check('scanner', 'BIQU AJAX TD1 und TD1S automatisch verbinden'), h('p', { className: 'small muted' }, 'Nur ein Programm kann den Scanner nutzen. Schalte das aus, wenn du ihn in HueForge brauchst.'),
      h('div', { className: 'setting' }, rowOf('s-scan', 'COM-Port', text('scanner_port', { placeholder: 'automatisch' }))))),
    tab('printer', h('section', { className: 'panel' }, h('h3', {}, 'Drucker und PrusaSlicer'), h('div', { className: 'setting' },
      rowOf('s-tools', 'Druckköpfe oder Materialplätze', h('input', { name: 'tool_count', type: 'number', min: 1, max: 16, value: st.tool_count })),
      rowOf('s-url', 'Adresse von PrusaSlicer', text('slicer_url')),
      rowOf('s-key', 'API-Schlüssel', text('slicer_key', { type: 'password' }))),
      h('p', { className: 'small muted' }, 'Den Schlüssel zeigt PrusaSlicer 3.0 unter „Preferences“, „Services“ beim MCP-Server an.'))),
    tab('general', h('section', { className: 'panel' }, h('h3', {}, 'Darstellung'), h('div', { className: 'setting' }, rowOf('s-theme', 'Farben', h('select', { name: 'theme', onchange: e => setTheme(e.target.value) },
      [['', 'Wie in Windows'], ['light', 'Hell'], ['dark', 'Dunkel']].map(([v, t]) => h('option', { value: v, selected: v === (st.theme ?? '') }, t)))))),
    h('section', { className: 'panel' }, h('h3', {}, 'Andere Waagen und Spulenhalter im Netzwerk'), check('network', 'Geräte im Heimnetz dürfen Gewicht und Tags melden'),
      state.network_error && h('p', { className: 'bad' }, state.network_error),
      st.network && h('dl', { className: 'facts' }, h('dt', {}, 'Adresse'), h('dd', {}, state.addresses.map(a => h('div', {}, h('code', {}, a)))), h('dt', {}, 'Geräteschlüssel'), h('dd', {}, h('code', {}, st.device_token)))),
    h('section', { className: 'panel' }, h('h3', {}, 'Updates'), check('update_check', 'Beim Start und einmal am Tag auf GitHub nach einer neuen Version suchen'),
      h('p', { className: 'small muted' }, 'Heruntergeladen wird erst, wenn du auf „Jetzt aktualisieren“ klickst. Rollen und Einstellungen bleiben erhalten.'),
      h('div', { className: 'row' }, state.release ? updateButton(state.release) : h('button', { type: 'button', onclick: act(async () => {
        const { release } = await api('POST', 'update/check');
        localStorage.removeItem('later');
        toast(release ? `Version ${release.version} ist verfügbar.` : 'Du benutzt die neueste Version.');
      }, 'Suche …') }, 'Jetzt suchen'), h('span', { className: 'muted small' }, state.release ? `Version ${state.release.version} ist verfügbar.` : `Du benutzt Version ${state.version}.`))),
    h('section', { className: 'panel' }, h('h3', {}, 'Programm'), check('background', 'Im Hintergrund weiterlaufen, wenn das Fenster geschlossen wird'),
      h('p', { className: 'small muted' }, 'Nur nötig, wenn Waage oder Spulenhalter auch ohne offenes Fenster Daten melden sollen.'))));
  // A field with a wrong value can be on a tab that is hidden.
  form.addEventListener('invalid', e => showSettingsTab(e.target.closest('[data-tab]').dataset.tab), true);
  const ids = Object.keys(settingsTabs);
  const tabs = h('div', { className: 'tabs', role: 'tablist', 'aria-label': 'Bereiche der Einstellungen', onkeydown: e => {
    const step = { ArrowRight: 1, ArrowLeft: -1 }[e.key];
    if (step) showSettingsTab(ids[(ids.indexOf(settingsTab) + step + ids.length) % ids.length], true);
  } }, ids.map(id => h('button', { role: 'tab', id: 'tab-' + id, onclick: () => showSettingsTab(id) }, settingsTabs[id])));
  return [h('h2', {}, 'Einstellungen'), tabs, h('section', { className: 'panel', id: 'station', 'data-tab': 'station' }), form,
    h('section', { className: 'panel', 'data-tab': 'general' }, h('h3', {}, 'Daten'), h('p', { className: 'muted' }, 'Gespeichert in ', h('code', {}, state.data_dir)),
      h('div', { className: 'row' }, h('a', { className: 'button', href: '/api/export.csv', download: 'filamente.csv' }, 'Als CSV exportieren'),
        h('button', { onclick: act(async () => { await api('POST', 'quit'); events.close(); document.body.replaceChildren(h('main', {}, h('p', {}, 'Der Filament-Manager ist beendet. Du kannst dieses Fenster schließen.'))); }) }, 'Programm beenden'), h('span', { className: 'push muted small' }, `Version ${state.version} · `, h('a', { href: 'licenses.txt', target: '_blank' }, 'Lizenzen')))),
    h('div', { className: 'row' }, h('button', { className: 'primary', type: 'submit', 'form': 'settings' }, 'Einstellungen speichern'), h('span', { id: 'unsaved', className: 'muted', role: 'status', hidden: true }, 'Es gibt ungespeicherte Änderungen.'))];
}

// The part of the settings that talks to the station. It is outside of the form, because its
// buttons act at once.
// The brightness of white paper is highest at one distance between LED and sensor. There a small
// change of the distance matters least, and that holds for every color.
function findDistance() {
  const near = 0.95, far = 0.8;
  let values = [], gain = 3, running = true;
  const bar = h('meter', { min: 0, max: 100, value: 0, 'aria-label': 'Helligkeit' });
  const number = h('b', { className: 'level' }, '–'), text = h('p', { role: 'status' }, 'Messe …');
  const reset = () => { values = []; gain = 3; text.className = ''; text.textContent = 'Messe …'; };
  openDialog(h('div', { className: 'body', id: 'distance' }, h('h2', { id: 'dialog-title' }, 'Besten Abstand finden'),
    h('ol', {}, h('li', {}, 'Weißes Papier direkt auf den Sensor legen.'), h('li', {}, 'Langsam wegbewegen, etwa einen Millimeter je Messung, bis auf 3 cm.'),
      h('li', {}, 'Zurück zu der Stelle, an der wieder fast 100 % stehen. Diesen Abstand ausmessen und im Gehäuse fest vorgeben.')),
    h('div', { className: 'row' }, number, h('div', { style: 'flex:1' }, bar)), text,
    h('p', { className: 'small muted' }, '100 % ist die hellste Stelle seit dem Start. Der Abstand gilt für alle Farben. Halte Fremdlicht fern und gleiche danach Weiß und Schwarz neu ab.'),
    h('div', { className: 'bar' }, h('button', { onclick: reset }, 'Neu beginnen'), h('span', { className: 'push' }), closeButton())));
  dialog.addEventListener('close', () => { running = false; }, { once: true });
  const box = $('#distance');
  (async () => {
    while (running && box.isConnected) {
      let m;
      const current = values;
      try { m = await api('POST', 'station/light', { gain }); } catch (err) {
        text.className = 'bad';
        text.textContent = err.message;
        await new Promise(done => setTimeout(done, 2000));
        continue;
      }
      if (current !== values) continue;
      gain = m.gain;
      if (m.saturated) { text.className = 'bad'; text.textContent = 'Zu hell. Bitte Fremdlicht abschirmen.'; continue; }
      values.push(m.light);
      const best = Math.max(...values), at = values.indexOf(best), level = best ? m.light / best : 0;
      bar.value = level * 100;
      number.textContent = `${Math.round(level * 100)} %`;
      // The brightest place is known only when it was darker on both sides of it.
      const found = Math.min(...values.slice(0, at + 1)) < far * best && Math.min(...values.slice(at)) < far * best;
      text.className = found && level < far ? 'warn' : '';
      text.textContent = !found ? 'Weiterbewegen, die hellste Stelle ist noch nicht gefunden.'
        : level >= near ? 'Gut. Das ist der beste Abstand.' : level >= far ? 'Fast. Noch etwas näher oder weiter weg.' : 'Zu weit vom besten Abstand entfernt. Näher heran oder weiter weg, bis der Wert steigt.';
    }
  })();
}

// The weight on the scale of the station, as long as it is fresh.
const stationGrams = () => state.station.connected && state.station.info.scale && state.scale && Date.now() - new Date(state.scale.at) < 60000 ? state.scale.grams : undefined;

function scaleNow() {
  const el = $('#scale-now'), w = state?.station.info?.weigh, grams = state && stationGrams();
  if (!el || !w) return;
  el.textContent = w.overload ? 'kein brauchbarer Messwert, Kabel der Wägezelle prüfen' : !w.tared ? 'gefunden, noch nicht abgeglichen' : !w.factor ? 'genullt, noch nicht abgeglichen'
    : grams === undefined ? 'bereit' : `${num(grams, 1)} g${state.scale.stable ? '' : ' (noch unruhig)'}`;
  el.className = w.overload || !w.factor ? 'warn' : '';
}

// What the station measured on its wires, with the most likely cause first.
function busReport(b) {
  const names = { 0x29: 'Farbsensor', 0x50: 'RFID-Reader' };
  const hex = list => list.map(a => `0x${a.toString(16)}` + (names[a] ? ` (${names[a]})` : '')).join(', ');
  const level = { ok: 'in Ordnung', open: 'kein Modul spürbar: Kabel oder Stromversorgung fehlt', low: 'wird auf GND gezogen: Kurzschluss oder ein Modul ohne Strom' };
  return h('div', {}, h('p', { className: 'warn' }, `Diagnose: ${b.hint}`), h('dl', { className: 'facts' },
    h('dt', {}, `SDA (D${b.sda})`), h('dd', {}, level[b.sda_level]), h('dt', {}, `SCL (D${b.scl})`), h('dd', {}, level[b.scl_level]),
    h('dt', {}, 'Gefunden'), h('dd', {}, hex(b.found) || 'nichts'), b.swapped.length > 0 && [h('dt', {}, 'Mit getauschten Leitungen'), h('dd', {}, hex(b.swapped))],
    b.elsewhere?.length > 0 && [h('dt', {}, 'Kabel vermutlich falsch in'), h('dd', {}, b.elsewhere.map(p => 'D' + p).join(', '))]));
}

const older = (a, b) => { const x = a.split('.').map(Number), y = b.split('.').map(Number), i = x.findIndex((v, k) => v !== y[k]); return i >= 0 && x[i] < y[i]; };

const flashSteps = { connect: 'Verbinde mit dem Board …', boot: 'Das Board startet nicht von selbst. Halte die Taste BOOT gedrückt, bis es hier weitergeht.', check: 'Prüfe …', erase: 'Lösche den alten Stand …', write: 'Übertrage …' };
let onFlash = null;

async function flashFirmware() {
  const ports = await api('GET', 'station/ports'), s = state.station;
  const wanted = s.via === 'usb' ? s.port : state.settings.station_port;
  const bridges = ports.filter(p => p.bridge);
  const known = s.via === 'usb' ? s.port : '';
  const port = h('select', { id: 'flash-port' }, h('option', { value: '' }, ports.length ? 'Bitte wählen' : 'Kein USB-Gerät gefunden'),
    ports.map(p => h('option', { value: p.name, selected: p.name === wanted || !wanted && bridges.length === 1 && p === bridges[0] }, p.product && !p.product.includes(p.name) ? `${p.name} (${p.product})` : p.product || p.name)));
  const text = h('p', { role: 'status' }), bar = h('progress', { max: 100, value: 0, style: 'width:100%', 'aria-label': 'Fortschritt' }), running = h('div', { hidden: true }, bar, text);
  const warn = h('p', { className: 'warn' });
  const check = () => { warn.hidden = !port.value || port.value === known; warn.textContent = `Ist an ${port.value} wirklich das Board der Station? Auf dem gewählten Gerät wird das Programm ersetzt. Ein Drucker an diesem Anschluss kann dabei neu starten.`; };
  port.addEventListener('change', check);
  check();
  const start = h('button', { className: 'primary', type: 'submit' }, `Firmware ${state.firmware} aufspielen`), cancel = h('button', { type: 'button', onclick: () => dialog.close() }, 'Abbrechen');
  const keepOpen = e => e.preventDefault();
  openDialog(h('form', { onsubmit: act(async () => {
    if (!port.value) { port.focus(); throw new Error('Bitte den Anschluss des Boards wählen'); }
    running.hidden = false;
    warn.hidden = port.disabled = cancel.disabled = true;
    text.className = '';
    text.textContent = flashSteps.connect;
    onFlash = p => { bar.value = p.percent; text.textContent = flashSteps[p.stage] + (p.stage === 'write' ? ` ${p.percent} %` : ''); text.className = p.stage === 'boot' ? 'warn' : ''; };
    dialog.addEventListener('cancel', keepOpen);
    try {
      await api('POST', 'station/flash', { port: port.value });
      await load();
      dialog.close();
      toast(`Firmware ${state.firmware} ist aufgespielt. Die Station startet neu und verbindet sich in einigen Sekunden.`);
    } catch (err) {
      text.className = 'bad';
      text.textContent = err.message;
      throw err;
    } finally {
      onFlash = null;
      dialog.removeEventListener('cancel', keepOpen);
      port.disabled = cancel.disabled = false;
    }
  }, 'Spiele auf …') }, h('h2', { id: 'dialog-title' }, 'Firmware der Station'),
    h('p', {}, 'Schließe das Board per USB an. Das Aufspielen dauert ein bis drei Minuten. Zieh das Kabel in dieser Zeit nicht ab.'),
    h('div', { className: 'setting' }, h('label', { htmlFor: 'flash-port' }, 'Anschluss'), port), warn, running,
    h('p', { className: 'small muted' }, 'WLAN, Pins und Abgleich bleiben erhalten. Geeignet für Boards mit klassischem ESP32 wie das HW-656A.'),
    h('div', { className: 'bar' }, start, cancel)));
}

let stationShown = '', knownGrams = ''; // typed values survive drawing the section again
const stationOpen = new Set(); // sections that stay open when the state changes
function renderStation() {
  const box = $('#station');
  if (!box) return;
  const s = state.station, i = s.info, cal = state.settings.station_color;
  const now = JSON.stringify([s, cal]);
  // Typing the password must survive a status message.
  if (box.childElementCount && (now === stationShown || box.contains(document.activeElement) && document.activeElement.tagName === 'INPUT')) return;
  stationShown = now;
  const section = (title, open, ...content) => h('details', { open: open || stationOpen.has(title), ontoggle: e => { stationOpen[e.target.open ? 'add' : 'delete'](title); } }, h('summary', {}, title), content);
  const usb = s.via === 'usb';
  const run = (path, body, done, wait) => act(async () => { await api('POST', 'station/' + path, body?.()); document.activeElement?.blur(); await load(); toast(done); }, wait);
  if (!s.connected) {
    box.replaceChildren(h('h3', {}, 'Filament-Station'), h('p', { className: s.error ? 'bad' : 'muted' }, s.error || 'Keine Station verbunden. Schließe sie per USB an und wähle unten den COM-Port.'),
      h('p', { className: 'small muted' }, 'Neues Board oder keine Antwort? Dann spiele zuerst die Firmware auf.'), h('div', { className: 'row' }, h('button', { onclick: act(flashFirmware) }, 'Firmware aufspielen')));
    return;
  }
  const old = i.firmware && older(i.firmware, state.firmware);
  const part = (ok, name) => h('dd', { className: ok ? '' : 'warn' }, ok ? name : 'nicht gefunden, bitte Kabel prüfen');
  const ssid = h('input', { value: i.wifi.ssid, maxLength: 32, autocomplete: 'off', id: 'st-ssid' });
  const password = h('input', { type: 'password', maxLength: 64, autocomplete: 'off', id: 'st-pass' });
  const known = h('input', { type: 'color', value: '#ff0000', 'aria-label': 'Bekannte Farbe' });
  const knownText = h('input', { placeholder: '#RRGGBB', maxLength: 7, value: '#FF0000', id: 'st-known' });
  known.addEventListener('input', () => { knownText.value = known.value.toUpperCase(); });
  const grams = h('input', { inputMode: 'decimal', autocomplete: 'off', id: 'st-grams', value: knownGrams, oninput: e => { knownGrams = e.target.value; }, style: 'width:110px', 'aria-label': 'Bekanntes Gewicht in Gramm' });
  const pins = Object.entries(i.pins).map(([name, value]) => [h('label', { htmlFor: 'pin-' + name }, h('code', {}, name)), h('input', { type: 'number', min: -1, max: 48, value, id: 'pin-' + name })]);
  box.replaceChildren(...[h('h3', {}, 'Filament-Station'),
    h('dl', { className: 'facts' }, h('dt', {}, 'Verbindung'), h('dd', {}, usb ? `USB (${s.port})` : `WLAN (${s.port})`), h('dt', {}, 'RFID-Reader'), part(i.nfc, 'bereit'), h('dt', {}, 'Tag'), h('dd', { className: i.other ? 'warn' : '' }, i.uid ? h('code', {}, i.uid) : i.other ? `${i.other} passt nicht, nötig ist ICODE SLIX2 (NFC-V)` : 'keiner erkannt'), h('dt', {}, 'Farbsensor'), part(i.color, cal ? 'bereit' : 'bereit, noch nicht abgeglichen'),
      h('dt', {}, 'Waage'), i.scale ? h('dd', { id: 'scale-now' }) : h('dd', { className: 'muted' }, i.weigh ? 'nicht gefunden, sonst Kabel zum HX711 prüfen' : 'braucht Firmware 0.2.1 oder neuer'),
      h('dt', {}, 'WLAN'), h('dd', {}, i.wifi.connected ? `${i.wifi.ssid}, ${i.wifi.ip}` : i.wifi.ssid ? `${i.wifi.ssid}, keine Verbindung` : 'nicht eingerichtet'), h('dt', {}, 'Firmware'), h('dd', {}, i.firmware, old && h('span', { className: 'warn' }, ` (neu: ${state.firmware})`))),
    old && h('div', { className: 'row' }, h('button', { className: 'primary', onclick: act(flashFirmware) }, 'Neue Firmware aufspielen')),
    i.diagnosis?.map(busReport),
    i.color && section('Farbsensor abgleichen', !cal,
      h('p', {}, 'Vor dem Bau des Gehäuses: Ein fester Abstand passt für alle Farben.'),
      h('div', { className: 'row' }, h('button', { onclick: findDistance }, 'Besten Abstand finden')),
      h('p', {}, '1. Weißes Papier genau dort auflegen, wo später das Filament liegt.'),
      h('div', { className: 'row' }, h('button', { onclick: run('calibrate', () => ({ target: 'white' }), 'Weiß gespeichert', 'Messe …') }, 'Weiß messen')),
      cal && [h('p', {}, '2. Nichts oder etwas Mattschwarzes auflegen (empfohlen).'),
        h('div', { className: 'row' }, h('button', { onclick: run('calibrate', () => ({ target: 'black' }), 'Schwarz gespeichert', 'Messe …') }, 'Schwarz messen')),
        h('p', {}, `3. Rollen auflegen, deren Farbe du kennst, zum Beispiel vom TD1S. Fünf kräftige Farben verbessern das Ergebnis deutlich. Bisher: ${cal.samples?.length ?? 0}.`),
        h('div', { className: 'row' }, knownText, known, h('button', { onclick: run('calibrate', () => ({ target: knownText.value.trim() }), 'Farbe gespeichert', 'Messe …') }, 'Als diese Farbe messen')),
        h('p', { className: 'small muted' }, 'Ein neuer Abgleich auf Weiß oder Schwarz löscht die bekannten Farben.')]),
    i.scale && i.weigh && section('Waage abgleichen', !i.weigh.factor,
      h('p', {}, '1. Alles von der Waage nehmen. Die Halterung für die Rolle bleibt drauf.'),
      h('div', { className: 'row' }, h('button', { onclick: run('tare', null, 'Waage genullt', 'Messe …') }, 'Waage nullen')),
      i.weigh.tared && [h('p', {}, '2. Etwas mit bekanntem Gewicht auflegen, am besten 500 g oder mehr. Das kann auch eine Rolle sein, die du auf einer Küchenwaage gewogen hast.'),
        !i.weigh.factor && h('p', { id: 'scale-signal', hidden: true }),
        h('div', { className: 'row' }, grams, 'g', h('button', { onclick: run('scale', () => { const v = parse(grams.value); if (!(v > 0)) { grams.focus(); throw new Error('Bitte das bekannte Gewicht in Gramm eingeben'); } return { grams: v }; }, 'Waage abgeglichen', 'Messe …') }, 'Mit diesem Gewicht abgleichen'))],
      h('p', { className: 'small muted' }, 'Der Abgleich ist einmal nötig und nach jedem Umbau. Zeigt die leere Waage später nicht 0 g, genügt Schritt 1.')),
    usb ? section('WLAN einrichten', !i.wifi.ssid, h('p', { className: 'muted' }, 'Danach läuft die Station auch ohne USB-Kabel am PC. Der ESP32 kann nur 2,4 GHz.'),
      h('div', { className: 'setting' }, h('label', { htmlFor: 'st-ssid' }, 'Name des WLANs'), ssid, h('label', { htmlFor: 'st-pass' }, 'Passwort'), password),
      h('div', { className: 'row' }, h('button', { onclick: run('wifi', () => ({ ssid: ssid.value, password: password.value }), 'Zugangsdaten übertragen. Die Verbindung dauert einige Sekunden.', 'Übertrage …') }, 'An die Station übertragen')))
      : h('p', { className: 'small muted' }, 'WLAN und Pins lassen sich nur per USB ändern.'),
    !old && section('Firmware', false, h('p', { className: 'muted' }, `Auf der Station läuft ${i.firmware}, das ist der neueste Stand.`), h('div', { className: 'row' }, h('button', { onclick: act(flashFirmware) }, 'Noch einmal aufspielen'))),
    usb && section('Pins für andere Boards', false, h('p', { className: 'muted' }, 'Nur ändern, wenn deine Verkabelung vom Bauplan abweicht. -1 bedeutet: nicht angeschlossen.'), h('div', { className: 'setting' }, pins),
      h('div', { className: 'row' }, h('button', { onclick: run('pins', () => Object.fromEntries(pins.map(([, input]) => [input.id.slice(4), Number(input.value)])), 'Gespeichert. Die Station startet neu.') }, 'Pins speichern')))].flat().filter(Boolean));
  scaleNow();
}

// --- start -----------------------------------------------------------------------------------

for (const b of document.querySelectorAll('nav button')) b.addEventListener('click', () => { view = b.dataset.view; b.blur(); render(); });

const events = new EventSource('/api/events');
let opened = false;
const refresh = () => load().catch(err => toast(err.message));
events.onopen = () => { if (opened) refresh(); opened = true; };
addEventListener('pagehide', () => navigator.sendBeacon('/api/closing'));
events.addEventListener('changed', refresh);
events.addEventListener('status', refresh);
events.addEventListener('scan', e => {
  const scan = JSON.parse(e.data);
  if (onScan) onScan(scan);
  else if (!dialog.open || $('[data-blank]', dialog)) editSpool({ color: scan.color, td: scan.td }, scan.td === undefined ? 'Die Farbe kommt von der Filament-Station.' : 'Farbe und TD-Wert kommen vom Farbscanner.');
  else toast(`Gemessen: ${scan.color}`);
});
events.addEventListener('tag', async e => {
  const { uid } = JSON.parse(e.data);
  await load().catch(() => {});
  if (!uid || !stationReads() || busy || dialog.open && !passive) return;
  busy = true;
  try { await readTag(); } catch (err) { toast(err.message); } finally { busy = false; }
});
events.addEventListener('signal', e => {
  const el = $('#scale-signal'), { change, spread } = JSON.parse(e.data);
  if (!el) return;
  const bad = spread > 40000;
  el.hidden = false;
  el.className = bad ? 'warn' : '';
  el.textContent = `Messsignal: ${num(change, 0)}, Schwankung ${num(spread, 0)}. ` + (bad ? 'Das Signal springt zu stark, prüfe die Kabel der Wägezelle und zum HX711.' : 'Drück leicht mit dem Finger auf die Waage, die erste Zahl muss sich dabei deutlich ändern.');
});
events.addEventListener('flash', e => onFlash?.(JSON.parse(e.data)));
events.addEventListener('problem', e => toast(JSON.parse(e.data)));
events.addEventListener('scale', e => { state.scale = JSON.parse(e.data); onScale?.(); scaleNow(); });
refresh();
