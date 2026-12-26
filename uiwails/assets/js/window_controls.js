  import { Events, Window } from '/wails/runtime.js';

  if (!isTunnelEditorWindow) {
    const maximize = $('windowMaximize');
    function setMaximized(value) {
      maximize.classList.toggle('maximized', value);
      renderWindowControls();
    }

    $('windowMinimize').addEventListener('click', () => run(() => Window.Minimise()));
    maximize.addEventListener('click', () => run(() => Window.ToggleMaximise()));
    $('windowClose').addEventListener('click', () => run(() => Window.Close()));
    $('windowDrag').addEventListener('dblclick', () => run(() => Window.ToggleMaximise()));
    $('windowUpdateSlot').addEventListener('dblclick', (event) => {
      if (event.target === $('windowUpdateSlot')) run(() => Window.ToggleMaximise());
    });
    Events.On('windows:WindowMaximise', () => setMaximized(true));
    Events.On('windows:WindowRestore', () => setMaximized(false));
    $('windowControls').hidden = false;
    run(async () => setMaximized(await Window.IsMaximised()));
  }
