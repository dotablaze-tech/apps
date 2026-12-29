(() => {
  const { createPanel, connectObs } = globalThis.MultistreamPanel;
  const params = new URLSearchParams(location.search);
  const PASSWORD_KEY = 'multistream-obs-password';
  const panel = createPanel({
    targets: [
      { id: 'youtube', label: 'YouTube', name: params.get('youtube') },
      { id: 'kick', label: 'Kick', name: params.get('kick') },
    ].map((t) => ({ ...t, name: t.name ?? t.label })),
    // A mistyped value must not switch the cut-off off.
    graceMs:
      (Number.parseFloat(params.get('grace')) >= 0
        ? Number.parseFloat(params.get('grace'))
        : 60) * 1000,
  });
  const el = (id) => document.getElementById(id);
  let obs;

  function connect() {
    obs?.close();
    panel.disconnected();
    obs = connectObs({
      panel,
      port: params.get('port'),
      password: localStorage.getItem(PASSWORD_KEY) ?? '',
    });
  }

  function node(tag, className, text) {
    const n = document.createElement(tag);
    n.className = className;
    n.textContent = text;
    return n;
  }

  let drawn = '';
  function render() {
    const view = panel.view(Date.now());
    const refused = obs.error();
    const next = JSON.stringify([view, refused]);
    if (next === drawn) return;
    drawn = next;

    el('start').disabled = !view.canStart;
    el('stop').disabled = !view.canStop;
    el('warnings').replaceChildren(
      ...[refused, ...view.warnings]
        .filter(Boolean)
        .map((text) => node('p', 'warning', text)),
    );
    el('rows').replaceChildren(
      ...view.rows.map((row) => {
        const item = document.createElement('li');
        item.dataset.id = row.id;
        item.append(
          node('span', '', row.label),
          node('span', `state ${row.state}`, row.state),
        );
        if (row.detail) item.append(node('span', 'detail', row.detail));
        return item;
      }),
    );
    el('dismiss').hidden = !view.unconfirmed;
    el('signin').hidden = view.connected;
  }

  el('start').onclick = () => obs.run(panel.startAll(Date.now()));
  el('stop').onclick = () => obs.run(panel.stopAll(Date.now()));
  el('dismiss').onclick = () => {
    panel.dismiss();
    render();
  };
  el('signin').onsubmit = (e) => {
    e.preventDefault();
    localStorage.setItem(PASSWORD_KEY, el('password').value);
    el('password').value = '';
    connect();
  };

  connect();
  render();
  setInterval(render, 250);
})();
