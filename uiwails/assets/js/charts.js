'use strict';
// The connection chart uses local tunnel counters, not the panel's device history.
const heroTrafficWindow = 60000;
const heroTrafficLead = 4500;
const heroTrafficWidth = 200;
const heroTrafficRight = 197;
const heroTrafficScale = heroTrafficRight / heroTrafficWindow;
const heroTrafficBaseline = 54;
const heroTrafficZoomDuration = 500;
function newHeroTraffic() {
  return {previous: null, rates: [], anchor: null, drawn: null, zoom: null, frame: 0, nextAverageAt: 0};
}
const emptyHeroTraffic = newHeroTraffic();
const tunnelGraphs = new Map();
let heroTraffic = emptyHeroTraffic;
const heroTrafficReducedMotion = matchMedia('(prefers-reduced-motion: reduce)');

function bufferedHeroTrafficTime(traffic, now) {
  const anchor = traffic.anchor;
  // Only elapsed durations cross the browser and tunnel clock domains.
  return anchor.at + (now - anchor.local) - heroTrafficLead;
}

function updateHeroTraffic(traffic, sample, now) {
  if (!sample) return;
  const prev = traffic.previous;
  if (prev && sample.at <= prev.at) return;
  traffic.previous = sample;
  if (!prev) return;
  if (sample.rxBytes < prev.rxBytes || sample.txBytes < prev.txBytes) {
    traffic.rates.length = 0;
    traffic.anchor = null;
    traffic.drawn = null;
    traffic.zoom = null;
    return;
  }
  const rates = traffic.rates;
  const seconds = (sample.at - prev.at) / 1000;
  rates.push({
    start: prev.at, at: sample.at, down: (sample.rxBytes - prev.rxBytes) / seconds,
    up: (sample.txBytes - prev.txBytes) / seconds,
  });
  if (!traffic.anchor) traffic.anchor = {at: sample.at, local: now};
  if (rates.length === 2) {
    // If the second rate arrived late, start the first complete segment
    // beyond the clip edge instead of revealing it halfway across the plot.
    const entry = rates[0].at - (heroTrafficWidth - heroTrafficRight + 1) / heroTrafficScale;
    if (bufferedHeroTrafficTime(traffic, now) > entry) {
      traffic.anchor = {at: entry + heroTrafficLead, local: now};
    }
  }
  // Keep the segment that crosses the left edge so it can be clipped.
  const cutoff = Math.min(sample.at, bufferedHeroTrafficTime(traffic, now)) - heroTrafficWindow;
  while (rates.length > 1 && rates[1].at <= cutoff) rates.shift();
}

function updateTunnelGraphs(next) {
  const running = next.tunnelTraffic || {};
  const now = performance.now();
  for (const [name, counters] of Object.entries(running)) {
    let entry = tunnelGraphs.get(name);
    if (!entry || entry.key !== counters.profileKey) {
      entry = {key: counters.profileKey, traffic: newHeroTraffic()};
      tunnelGraphs.set(name, entry);
    }
    updateHeroTraffic(entry.traffic, counters.sample, now);
  }
  for (const name of tunnelGraphs.keys()) {
    if (!Object.hasOwn(running, name)) tunnelGraphs.delete(name);
  }

  const primary = next.primary;
  const entry = tunnelGraphs.get(primary.name.toLowerCase());
  const selected = primary.state === 'connected' && entry && (!primary.profileKey || entry.key === primary.profileKey)
    ? entry.traffic : emptyHeroTraffic;
  if (heroTraffic === selected) return;
  if (heroTraffic.frame) cancelAnimationFrame(heroTraffic.frame);
  heroTraffic.frame = 0;
  heroTraffic = selected;
  heroTraffic.drawn = null;
}

function currentHeroTrafficZoom(now) {
  if (heroTrafficReducedMotion.matches) return 1;
  const {from, at} = heroTraffic.zoom;
  const t = Math.max(0, Math.min(1, (now - at) / heroTrafficZoomDuration));
  const eased = t * t * (3 - 2 * t);
  return from * (1 - eased) + eased;
}

function heroTrafficCurve(points) {
  if (points.length < 2) return '';
  const slopes = points.slice(1).map(([x, y], i) => (y - points[i][1]) / (x - points[i][0]));
  const tangent = (i) => {
    if (i === 0) return slopes[0];
    if (i === slopes.length) return slopes[i - 1];
    const before = slopes[i - 1], after = slopes[i];
    // Keep a continuous slope on hillsides and prevent overshoot at turns.
    return before * after > 0 ? Math.sign(before) * Math.min(Math.abs(before), Math.abs(after)) : 0;
  };
  let path = 'M' + points[0].join(',');
  for (let i = 1; i < points.length; i++) {
    const [x, y] = points[i - 1], [nextX, nextY] = points[i];
    const arm = (nextX - x) / 3;
    path += 'C' + (x + arm) + ',' + (y + arm * tangent(i - 1)) + ' ' +
      (nextX - arm) + ',' + (nextY - arm * tangent(i)) + ' ' + nextX + ',' + nextY;
  }
  return path;
}

function drawHeroTraffic(rates, last, now) {
  const peak = Math.max(1, ...rates.map((rate) => Math.max(rate.down, rate.up)));
  const zoom = heroTraffic.zoom;
  if (!zoom || zoom.peak !== peak) {
    // Compensate for the new path coordinates before easing toward the new scale.
    const from = zoom ? currentHeroTrafficZoom(now) * peak / zoom.peak : 1;
    heroTraffic.zoom = {peak, from, at: now};
  }
  for (const [key, suffix] of [['down', 'Down'], ['up', 'Up']]) {
    const points = rates.map((rate) => [
      heroTrafficRight + (rate.at - last.at) * heroTrafficScale, heroTrafficBaseline - 52 * rate[key] / peak,
    ]);
    const [x, y] = points[points.length - 1];
    const path = heroTrafficCurve(points);
    $('heroTraffic' + suffix).setAttribute('d', path);
    $('heroTrafficFill' + suffix).setAttribute('d',
      path ? path + 'L' + x + ',' + heroTrafficBaseline + 'H' + points[0][0] + 'Z' : '');
    const dot = $('heroTrafficDot' + suffix);
    dot.setAttribute('cx', x);
    dot.setAttribute('cy', y);
  }
}

function renderHeroTrafficAverage(rightAt) {
  const leftAt = rightAt - heroTrafficWindow;
  let duration = 0, down = 0, up = 0;
  for (const rate of heroTraffic.rates) {
    // Samples can arrive unevenly. Count only the part of each interval
    // inside the visible window, without treating missing time as idle.
    const overlap = Math.max(0, Math.min(rate.at, rightAt) - Math.max(rate.start, leftAt));
    duration += overlap;
    down += rate.down * overlap;
    up += rate.up * overlap;
  }
  for (const [id, total] of [['heroRateDown', down], ['heroRateUp', up]]) {
    const node = $(id);
    const text = duration ? trafficRate(total / duration) : '—';
    if (node.textContent !== text) node.textContent = text;
  }
}

function positionHeroTraffic(now, refreshAverage = false) {
  const last = heroTraffic.rates[heroTraffic.rates.length - 1];
  const rightAt = heroTrafficReducedMotion.matches ? last.at : bufferedHeroTrafficTime(heroTraffic, now);
  const offset = (last.at - rightAt) * heroTrafficScale;
  const zoom = currentHeroTrafficZoom(now);
  const y = heroTrafficBaseline * (1 - zoom);
  $('heroTrafficSeries').setAttribute('transform', 'matrix(1 0 0 ' + zoom + ' ' + offset.toFixed(3) + ' ' + y + ')');
  const moving = offset > -heroTrafficWidth;
  if (refreshAverage || now >= heroTraffic.nextAverageAt || !moving) {
    renderHeroTrafficAverage(rightAt);
    heroTraffic.nextAverageAt = now + 250;
  }
  return moving;
}

function animateHeroTraffic(now) {
  heroTraffic.frame = 0;
  if (positionHeroTraffic(now)) heroTraffic.frame = requestAnimationFrame(animateHeroTraffic);
}

function syncHeroTrafficMotion() {
  const visible = heroTraffic.rates.length && view === 'dashboard' && !heroCompact && !document.hidden;
  if (!visible || heroTraffic.rates.length < 2 || heroTrafficReducedMotion.matches) {
    if (heroTraffic.frame) cancelAnimationFrame(heroTraffic.frame);
    heroTraffic.frame = 0;
    if (visible && heroTrafficReducedMotion.matches) positionHeroTraffic(performance.now(), true);
  } else if (!heroTraffic.frame) {
    animateHeroTraffic(performance.now());
  }
}

document.addEventListener('visibilitychange', syncHeroTrafficMotion);
heroTrafficReducedMotion.addEventListener('change', syncHeroTrafficMotion);

function renderHeroTraffic() {
  const host = $('heroTraffic');
  const rates = heroTraffic.rates;
  const connected = state.primary.state === 'connected';
  const working = busy();
  const hasPlot = connected && rates.length > 0;
  host.hidden = !connected && !working;
  $('heroTrafficPlot').hidden = !hasPlot;
  const label = $('busyLabel');
  label.hidden = !working;
  const text = working ? t('Working…', 'Выполняется…') : '';
  if (label.textContent !== text) label.textContent = text;

  const notice = $('heroTrafficNotice');
  notice.hidden = !connected || hasPlot || working;
  if (!notice.hidden) {
    notice.textContent = heroTraffic.previous
      ? t('Collecting traffic data…', 'Сбор данных трафика…') : trafficUnavailable();
  }
  if (!hasPlot) {
    syncHeroTrafficMotion();
    return;
  }
  const last = rates[rates.length - 1];
  if (heroTraffic.drawn !== last) {
    const now = performance.now();
    drawHeroTraffic(rates, last, now);
    positionHeroTraffic(now, true);
    heroTraffic.drawn = last;
  }
  syncHeroTrafficMotion();
  $('heroTrafficRates').title = t('Average speed over the visible part of the chart',
    'Средняя скорость за видимый период графика');
  for (const [id, label] of [
    ['heroRateDownLabel', t('↓ Download', '↓ Приём')],
    ['heroRateUpLabel', t('↑ Upload', '↑ Отправка')],
  ]) {
    const node = $(id);
    if (node.textContent !== label) node.textContent = label;
  }
}

function trafficSize(value) {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let n = Number(value) || 0, i = 0;
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
  return (i === 0 ? String(Math.round(n)) : n.toFixed(1)) + ' ' + units[i];
}

function trafficRate(value) { return trafficSize(value) + '/s'; }

function trafficClock(ts) {
  const d = new Date(Number(ts) * 1000);
  const pad = (n) => String(n).padStart(2, '0');
  const hm = pad(d.getHours()) + ':' + pad(d.getMinutes());
  return d.toDateString() === new Date().toDateString()
    ? hm
    : pad(d.getDate()) + '.' + pad(d.getMonth() + 1) + ' ' + hm;
}

// Mirrors the panel chart: bytes per second per bucket, newest on the left,
// a gap in the samples breaks the line instead of drawing through it.
function buildTrafficChart(data, width) {
  const source = (data && data.points) || [];
  if (!source.length) return null;
  const step = Number(data.step) > 0 ? Number(data.step) : 300;
  const now = Number(data.now) || Math.floor(Date.now() / 1000);
  const since = Number(data.since) || (now - 24 * 60 * 60);
  const span = Math.max(now - since, 1);
  const height = Math.max(140, Math.round(width * 0.255));
  const top = 10, bottom = height - 5, gutter = 64;
  const plot = bottom - top;
  const bucket = Math.max(step, Math.ceil(span / 240 / step) * step);

  const sums = new Map();
  const extent = new Map();
  let totalRx = 0, totalTx = 0;
  for (const raw of source) {
    const rx = Number(raw.rx) || 0, tx = Number(raw.tx) || 0;
    const ts = Number(raw.ts) || 0;
    totalRx += rx;
    totalTx += tx;
    const key = Math.min(Math.max(0, Math.floor((ts - since) / bucket)), Math.floor((span - 1) / bucket));
    const pair = sums.get(key) || [0, 0];
    pair[0] += rx;
    pair[1] += tx;
    sums.set(key, pair);
    const edge = extent.get(key) || [ts, ts];
    edge[1] = Math.max(edge[1], ts);
    extent.set(key, edge);
  }
  if (!sums.size) return null;

  let peak = 0;
  for (const pair of sums.values()) peak = Math.max(peak, pair[0], pair[1]);
  peak /= bucket;
  const scale = peak || 1;
  const round = (value) => Math.round(value * 100) / 100;
  const xAt = (key) => gutter + (1 - (key * bucket + bucket / 2) / span) * (width - gutter);
  const yAt = (value) => bottom - (value / scale) * plot;

  const smooth = (items, key) => {
    if (items.length < 2) return '';
    if (items.length === 2) return ' L ' + round(items[1].x) + ',' + round(items[1][key]);
    const parts = [];
    for (let index = 0; index < items.length - 1; index++) {
      const p0 = items[Math.max(index - 1, 0)];
      const p1 = items[index];
      const p2 = items[index + 1];
      const p3 = items[Math.min(index + 2, items.length - 1)];
      const c1x = p1.x + (p2.x - p0.x) / 6;
      const c1y = Math.min(Math.max(p1[key] + (p2[key] - p0[key]) / 6, top), bottom);
      const c2x = p2.x - (p3.x - p1.x) / 6;
      const c2y = Math.min(Math.max(p2[key] - (p3[key] - p1[key]) / 6, top), bottom);
      parts.push('C ' + round(c1x) + ',' + round(c1y) + ' ' + round(c2x) + ',' + round(c2y) +
        ' ' + round(p2.x) + ',' + round(p2[key]));
    }
    return ' ' + parts.join(' ');
  };

  const runs = [];
  const points = [];
  let run = [];
  let previous = null;
  const keys = Array.from(sums.keys()).sort((a, b) => a - b);
  for (const key of keys) {
    if (previous !== null && key - previous > 1) {
      runs.push(run);
      run = [];
    }
    const pair = sums.get(key);
    const point = {
      x: round(xAt(key)),
      down: round(yAt(pair[1] / bucket)),
      up: round(yAt(pair[0] / bucket)),
      rx: pair[0],
      tx: pair[1],
      from: extent.get(key)[0],
      to: Math.min(now, extent.get(key)[1] + step),
    };
    points.push(point);
    run.push(point);
    previous = key;
  }
  if (run.length) runs.push(run);

  const paths = runs.filter((items) => items.length).map((items) => {
    const first = items[0], last = items[items.length - 1];
    const line = (key) => 'M ' + round(first.x) + ',' + round(first[key]) + smooth(items, key);
    const area = (key) => 'M ' + round(first.x) + ',' + bottom + ' L ' + round(first.x) + ',' +
      round(first[key]) + smooth(items, key) + ' L ' + round(last.x) + ',' + bottom + ' Z';
    return {
      down: line('down'),
      up: line('up'),
      area: items.length > 1 ? area('down') : '',
      areaUp: items.length > 1 ? area('up') : '',
    };
  });
  // A lone sample has no line, so it is drawn as a dot instead.
  const singles = runs.filter((items) => items.length === 1).map((items) => items[0]);

  const grid = [1, 2 / 3, 1 / 3, 0].map((fraction) => {
    const y = top + (1 - fraction) * plot;
    return {
      y: round(y),
      textY: round(y + 4),
      label: fraction ? trafficRate(peak * fraction) : '0',
    };
  });

  return {
    width, height, top, bottom, gutter, bucket, grid, paths, points, singles,
    totalRx, totalTx, peak, since, now,
  };
}

function trafficSVG(model) {
  const grid = model.grid.map((row) =>
    '<line class="traffic-grid" x1="' + model.gutter + '" x2="' + model.width + '" y1="' + row.y +
    '" y2="' + row.y + '"/><text x="0" y="' + row.textY + '">' + row.label + '</text>').join('');
  const paths = model.paths.map((path) =>
    (path.area ? '<path class="traffic-area traffic-area--down" d="' + path.area + '"/>' : '') +
    (path.areaUp ? '<path class="traffic-area traffic-area--up" d="' + path.areaUp + '"/>' : '') +
    '<path class="traffic-line traffic-line--down" d="' + path.down + '"/>' +
    '<path class="traffic-line traffic-line--up" d="' + path.up + '"/>').join('');
  const dots = (model.singles || []).map((point) =>
    '<circle class="traffic-dot traffic-dot--down" cx="' + point.x + '" cy="' + point.down + '" r="2.5"/>' +
    '<circle class="traffic-dot traffic-dot--up" cx="' + point.x + '" cy="' + point.up + '" r="2.5"/>').join('');
  return '<svg class="traffic-chart" viewBox="0 0 ' + model.width + ' ' + model.height +
    '" role="img" aria-label="' + t('Traffic chart', 'График трафика') + '">' +
    grid + paths + dots +
    '<line class="traffic-guide" x1="0" x2="0" y1="' + model.top + '" y2="' + model.bottom + '" visibility="hidden"/>' +
    '<circle class="traffic-dot traffic-dot--down traffic-cursor traffic-cursor--down" r="3.5" visibility="hidden"/>' +
    '<circle class="traffic-dot traffic-dot--up traffic-cursor traffic-cursor--up" r="3.5" visibility="hidden"/>' +
    '</svg>';
}

function bindTrafficChart(wrap, model) {
  const svg = wrap.querySelector('.traffic-chart');
  const tip = wrap.querySelector('.traffic-tooltip');
  const guide = wrap.querySelector('.traffic-guide');
  const dotDown = wrap.querySelector('.traffic-cursor--down');
  const dotUp = wrap.querySelector('.traffic-cursor--up');
  if (!svg || !tip || !model.points.length) return;
  const hide = () => {
    guide.setAttribute('visibility', 'hidden');
    dotDown.setAttribute('visibility', 'hidden');
    dotUp.setAttribute('visibility', 'hidden');
    tip.hidden = true;
  };
  const show = (point) => {
    guide.setAttribute('x1', point.x);
    guide.setAttribute('x2', point.x);
    guide.setAttribute('visibility', 'visible');
    dotDown.setAttribute('cx', point.x);
    dotDown.setAttribute('cy', point.down);
    dotDown.setAttribute('visibility', 'visible');
    dotUp.setAttribute('cx', point.x);
    dotUp.setAttribute('cy', point.up);
    dotUp.setAttribute('visibility', 'visible');
    const bucket = model.bucket >= 3600
      ? Math.round(model.bucket / 3600) + ' ' + t('h', 'ч')
      : Math.round(model.bucket / 60) + ' ' + t('min', 'мин');
    tip.textContent = trafficClock(point.from) +
      ' · ↓ ' + trafficRate(point.tx / model.bucket) + ' ↑ ' + trafficRate(point.rx / model.bucket) +
      '\n↓ ' + trafficSize(point.tx) + ' ↑ ' + trafficSize(point.rx) + ' · ' + bucket;
    tip.hidden = false;
    const box = svg.getBoundingClientRect();
    const scale = box.width / model.width;
    tip.style.left = Math.max(0,
      Math.min(point.x * scale - tip.offsetWidth / 2, box.width - tip.offsetWidth)) + 'px';
  };
  const at = (event) => {
    const box = svg.getBoundingClientRect();
    const x = (event.clientX - box.left) * model.width / box.width;
    let best = model.points[0];
    for (const point of model.points) {
      if (Math.abs(point.x - x) < Math.abs(best.x - x)) best = point;
    }
    show(best);
  };
  svg.addEventListener('pointermove', (event) => {
    if (event.pointerType && event.pointerType !== 'mouse' && event.pointerType !== 'pen') return;
    at(event);
  });
  svg.addEventListener('pointerdown', (event) => {
    if (event.pointerType === 'touch') at(event);
  });
  svg.addEventListener('pointerleave', hide);
}

async function loadDeviceTraffic(id) {
  const token = ++trafficLoadToken;
  try {
    const data = await deviceRequest('/api/devices/traffic', {id});
    if (data.error) throw new Error(data.error);
    if (token !== trafficLoadToken || selectedDevice !== id) return;
    deviceTraffic = {id, error: '', data};
  } catch (err) {
    if (token !== trafficLoadToken || selectedDevice !== id) return;
    deviceTraffic = {id, error: err.message, data: null};
  }
  if (devicesCache && view === 'devices') renderDevices();
}

function renderDeviceChart(chart, id, width) {
  const traffic = deviceTraffic?.id === id ? deviceTraffic : null;
  const model = buildTrafficChart(traffic?.data, width);
  const totals = el('div', 'traffic-totals');
  const wrap = el('div', 'traffic-wrap');
  const axis = el('div', 'traffic-axis');
  if (model) {
    for (const [kind, label, value] of [
      ['down', t('Downloaded', 'Скачано'), trafficSize(model.totalTx)],
      ['up', t('Uploaded', 'Отправлено'), trafficSize(model.totalRx)],
      ['peak', t('Peak', 'Пик'), trafficRate(model.peak)],
    ]) {
      const stat = el('div', 'traffic-stat');
      stat.append(el('span', 'traffic-key traffic-key--' + kind), el('span', 'muted', label), el('span', 'traffic-num', value));
      totals.appendChild(stat);
    }
    wrap.innerHTML = trafficSVG(model);
    const tip = el('div', 'traffic-tooltip');
    tip.setAttribute('role', 'status');
    tip.hidden = true;
    wrap.appendChild(tip);
    axis.append(el('span', null, trafficClock(model.now)), el('span', null, trafficClock(model.since)));
    bindTrafficChart(wrap, model);
  } else {
    const message = !traffic ? t('Loading traffic…', 'Загрузка трафика…')
      : traffic.error || t('No traffic recorded yet.', 'Трафик ещё не записан.');
    const empty = el('div', 'empty' + (traffic?.error ? ' failed' : ''), message);
    empty.setAttribute('role', 'status');
    wrap.appendChild(empty);
  }
  chart.append(totals, wrap, axis);
}
