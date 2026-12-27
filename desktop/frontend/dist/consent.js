// Izin ekrani: uygulama icinde (yeni kurulum) ve Windows Setup penceresinde (window.go.main.ConsentApp).
// Iki soru yanitlanmadan dugme etkinlesmez; on secim yoktur.
(function () {
  const $ = (id) => document.getElementById(id);
  const val = (n) => document.querySelector('input[name="' + n + '"]:checked')?.value || '';
  let handlers = null;

  function sync() { $('csOk').disabled = !(val('csSpecs') && val('csLevel')); }
  function open(h) {
    handlers = h;
    document.querySelectorAll('#csForm input[type="radio"]').forEach((r) => { r.checked = false; });
    $('csErr').hidden = true;
    sync();
    $('consent').hidden = false;
  }
  function close() { $('consent').hidden = true; handlers = null; }

  $('csForm').addEventListener('change', sync);
  $('csForm').addEventListener('submit', async (e) => {
    e.preventDefault();
    if (!handlers || !val('csSpecs') || !val('csLevel')) return;
    $('csOk').disabled = true;
    let err = '';
    try { err = await handlers.onSubmit(val('csSpecs'), val('csLevel')); } catch (x) { err = String(x); }
    if (err) { $('csErr').textContent = err; $('csErr').hidden = false; sync(); }
  });
  $('csPrivacy').addEventListener('click', () => handlers && handlers.onPrivacy());
  $('csCancel').addEventListener('click', () => handlers && handlers.onCancel && handlers.onCancel());

  window.ZConsent = { open, close };

  // Windows Setup kipi: yalniz ConsentApp baglidir.
  window.addEventListener('DOMContentLoaded', async () => {
    const setup = () => window.go?.main?.ConsentApp;
    for (let i = 0; i < 50 && !setup() && !window.go?.main?.App; i++) await new Promise((r) => setTimeout(r, 100));
    if (!setup()) return;
    if (window.ZTheme) window.ZTheme.apply();
    const info = await setup().Info();
    ZI18n.setLang(info.lang);
    $('csBar').hidden = true; // pencerenin kendi baslik cubugu var
    $('csOk').dataset.i18n = 'cs.install';
    $('csOk').textContent = t('cs.install');
    $('csCancel').hidden = false;
    $('csDir').textContent = info.dir; $('csDir').hidden = false;
    open({
      onSubmit: (specs, level) => setup().Submit(specs, level),
      onPrivacy: () => setup().OpenPrivacy(),
      onCancel: () => setup().Cancel(),
    });
  });
})();
