const motion = matchMedia('(prefers-reduced-motion: reduce)');
const environment = document.querySelector<HTMLSelectElement>('#environment');
const workflowPlayers: Array<() => void> = [];

function workflowMode() {
  const value = new URL(location.href).searchParams.get('multiplexer');
  return value === 'tmux' || value === 'herdr' ? value : 'none';
}

if (environment) {
  const sync = () => {
    const mode = workflowMode();
    environment.value = mode;
    const guide = document.querySelector<HTMLAnchorElement>('.environment a');
    if (guide) guide.hash = mode === 'none' ? 'shell' : mode;
    for (const copy of document.querySelectorAll<HTMLElement>('[data-setup]')) {
      copy.hidden = copy.dataset.setup !== mode;
    }
    for (const refresh of workflowPlayers) refresh();
  };
  environment.addEventListener('change', () => {
    const url = new URL(location.href);
    url.searchParams.set('multiplexer', environment.value);
    history.pushState(history.state, '', url);
    sync();
  });
  window.addEventListener('popstate', sync);
  window.addEventListener('pageshow', sync);
  sync();
}

for (const player of document.querySelectorAll<HTMLElement>('.player')) {
  const selector = player.querySelector<HTMLSelectElement>('[data-mode]');
  const get = (name: string) => player.querySelector<HTMLButtonElement>(`[data-${name}]`)!;
  const count = player.querySelector<HTMLElement>('.count')!;
  const tracks = [...player.querySelectorAll<HTMLElement>('.track')];
  let frames: HTMLElement[] = [];
  let index = 0;
  let playing = false;
  let visible = false;
  let transcript = false;
  let timer: number | undefined;
  function render() {
    clearTimeout(timer);
    player.classList.toggle('transcript', transcript);
    frames.forEach((frame, i) => {
      if (i > index && !transcript) {
        const output = frame.querySelector('output');
        if (output) output.value = '';
      }
      frame.hidden = !transcript && (player.hasAttribute('data-replace') ? i !== index : i > index);
    });
    const end = index === frames.length - 1;
    if (end) playing = false;
    const play = get('play');
    const replay = get('replay');
    const transferFocus = end && document.activeElement === play;
    play.hidden = end;
    play.textContent = playing ? 'Pause' : 'Play';
    if (transferFocus) replay.focus({ preventScroll: true });
    count.textContent = transcript ? 'All' : index + 1 + '/' + frames.length;
    get('all').setAttribute('aria-pressed', String(transcript));
    get('back').disabled = transcript || index === 0;
    get('next').disabled = transcript || end;
    if (playing && visible)
      timer = window.setTimeout(() => {
        index++;
        render();
      }, 1850);
  }
  function move(step: number, auto = false) {
    index = Math.max(0, Math.min(step, frames.length - 1));
    playing = auto;
    transcript = false;
    render();
  }
  let currentTrack: HTMLElement | undefined;
  function reset() {
    const active = selector?.selectedIndex ?? Math.max(0,
      tracks.findIndex(track => track.dataset.environment === workflowMode()));
    currentTrack = tracks[active];
    tracks.forEach((track, i) => (track.hidden = i !== active));
    frames = [...tracks[active].querySelectorAll<HTMLElement>('.frame')];
    move(0, !motion.matches);
    if (motion.matches) {
      transcript = true;
      render();
    }
  }
  player.querySelector<HTMLElement>('.controls')!.hidden = false;
  get('play').onclick = () => move(index, !playing);
  get('replay').onclick = () => {
    move(0);
    get('play').focus({ preventScroll: true });
  };
  get('back').onclick = () => move(index - 1);
  get('next').onclick = () => move(index + 1);
  get('all').onclick = () => {
    playing = false;
    transcript = !transcript;
    render();
  };
  player.addEventListener('keydown', (e) => {
    if (e.target instanceof HTMLSelectElement) return;
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      e.preventDefault();
      move(index + (e.key === 'ArrowLeft' ? -1 : 1));
    }
  });
  selector?.addEventListener('change', reset);
  if (environment && tracks.length > 1 && !selector) {
    workflowPlayers.push(() => {
      if (currentTrack?.dataset.environment !== workflowMode()) reset();
    });
  }
  motion.addEventListener('change', reset);
  reset();
  new IntersectionObserver(
    ([entry]) => {
      visible = entry.isIntersecting;
      render();
    },
    { threshold: 0.15 },
  ).observe(player);
}
