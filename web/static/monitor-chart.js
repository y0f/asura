// The response time chart on a monitor's page.
(function () {
    'use strict';

    const SPANS = { '1h': 3600, '6h': 6 * 3600, '24h': 86400, '7d': 7 * 86400, '30d': 30 * 86400 };
    const STATUS_LABELS = { up: 'Up', down: 'Down', degraded: 'Degraded' };
    // The server writes numbers this way too.
    const number = new Intl.NumberFormat('en-US');

    function milliseconds(value) { return number.format(value) + ' ms'; }

    // Axis labels: the time of day, or the date at midnight and for longer steps.
    // The chart would cut off one at its right edge.
    function timeLabels(u, splits, axis, space, step) {
        const { min, max } = u.scales.x;
        return splits.map(seconds => {
            if ((max - seconds) / (max - min) * u.width < space / 4) return '';
            const date = new Date(seconds * 1000);
            const clock = formatTime(date, 'clock');
            return step >= 86400 || clock === '00:00' ? formatTime(date, 'day') : clock;
        });
    }

    // About four even steps from zero to at least max.
    function scaleSteps(max) {
        const rough = Math.max(1, max / 4);
        const magnitude = 10 ** Math.floor(Math.log10(rough));
        const step = [1, 2, 2.5, 5, 10].find(n => n * magnitude >= rough) * magnitude;
        return Array.from({ length: Math.max(1, Math.ceil(max / step)) + 1 }, (_, i) => i * step);
    }

    function monitorChart() {
        return {
            range: '24h',
            loading: true,
            chart: null,
            points: [],
            incidents: [],
            limit: 0,
            chartUrl: '',
            loadedRange: '',
            loadedAt: 0,
            error: '',
            request: null,
            destroyed: false,
            get summary() {
                const failed = this.points.filter(p => p.s === 'down').length;
                const degraded = this.points.filter(p => p.s === 'degraded').length;
                const parts = ['Response time for ' + this.loadedRange + ': ' + this.points.length +
                    ' data points, ' + failed + ' down points, ' + degraded + ' degraded points.'];
                if (this.incidents.length) parts.push('Incidents: ' + this.incidents.map(i => STATUS_LABELS[i.status] + ' ' + this.period(i)).join('; ') + '.');
                if (this.limit) parts.push('Limit ' + milliseconds(this.limit) + '.');
                return parts.join(' ');
            },
            async fetchData() {
                if (this.request) this.request.abort();
                const request = new AbortController();
                this.request = request;
                const range = this.range;
                this.loading = true;
                this.error = '';
                try {
                    const resp = await fetch(this.chartUrl + '?range=' + encodeURIComponent(range), {
                        credentials: 'same-origin', signal: request.signal,
                    });
                    if (!resp.ok) throw new Error('Chart request failed');
                    const data = await resp.json();
                    const points = data.points == null ? [] : data.points;
                    if (!Array.isArray(points) || !points.every(p => p && Number.isFinite(p.ts) && Number.isFinite(p.rt))) {
                        throw new Error('Invalid chart response');
                    }
                    if (request !== this.request || this.destroyed) return;
                    this.points = points;
                    this.loadedRange = range;
                    this.loadedAt = Date.now() / 1000;
                    this.readContext();
                } catch (e) {
                    if (request.signal.aborted || request !== this.request || this.destroyed) return;
                    this.error = 'Could not update the chart.';
                } finally {
                    if (request === this.request && !this.destroyed) {
                        this.loading = false;
                        this.$nextTick(() => this.render());
                    }
                }
            },
            // Refreshes replace the element around the chart, so look it up each time.
            readContext() {
                const { chartIncidents, chartLimit } = this.$root.closest('[data-chart-incidents]').dataset;
                const from = this.loadedAt - SPANS[this.loadedRange];
                this.incidents = JSON.parse(chartIncidents).filter(i => (i.end ?? this.loadedAt) >= from);
                this.limit = Number(chartLimit);
            },
            // "04:14 to 04:18", with the date of what did not happen today.
            period(incident) {
                const day = seconds => formatTime(new Date(seconds * 1000), 'day');
                const clock = seconds => formatTime(new Date(seconds * 1000), 'clock');
                const moment = seconds => day(seconds) === day(this.loadedAt) ? clock(seconds) : day(seconds) + ', ' + clock(seconds);
                if (!incident.end) return 'since ' + moment(incident.start);
                return moment(incident.start) + ' to ' + (day(incident.start) === day(incident.end) ? clock(incident.end) : moment(incident.end));
            },
            createLabels() {
                this.$refs.labels.replaceChildren(...this.incidents.map(incident => {
                    const label = document.createElement('div');
                    const time = document.createElement('div');
                    time.textContent = this.period(incident);
                    label.append(this.$root.querySelector(`template[data-status="${incident.status}"]`).content.cloneNode(true), time);
                    return label;
                }));
            },
            // Newest first, each label ends where its incident does. One without
            // room is left out: the tooltip and the table still name its incident.
            placeLabels(u) {
                const labels = this.$refs.labels.children;
                const plot = u.over.offsetLeft;
                let free = Infinity;
                this.incidents.forEach((incident, i) => {
                    const label = labels[i];
                    label.hidden = false;
                    const width = label.offsetWidth;
                    const right = Math.max(width, plot + Math.min(u.valToPos(incident.end ?? this.loadedAt, 'x'), u.over.clientWidth));
                    label.hidden = right > free;
                    if (label.hidden) return;
                    label.style.left = right - width + 'px';
                    free = right - width - 12;
                });
            },
            render() {
                const el = this.$refs.chart;
                const tip = this.$refs.tooltip;
                if (!el || this.destroyed) return;
                if (this.chart) { this.chart.destroy(); this.chart = null; }
                tip.hidden = true;
                this.createLabels();
                if (!this.points.length) return;
                const { incidents, limit, points, loadedAt } = this;
                const ts = points.map(p => p.ts);
                // A point can cover many checks: one that failed does not hide the response of the others.
                const rt = points.map(p => p.s === 'down' && !p.rt ? null : p.rt);
                const timeRange = [loadedAt - SPANS[this.loadedRange], loadedAt];
                const during = seconds => incidents.find(i => i.start <= seconds && seconds <= (i.end ?? loadedAt));
                const highest = Math.max(0, ...rt);
                // A limit far above the line would flatten it.
                const showLimit = limit > 0 && limit <= 5 * highest;
                const steps = scaleSteps(Math.max(highest * 1.05, showLimit ? limit * 1.1 : 0));
                const cs = getComputedStyle(document.documentElement);
                const color = name => cs.getPropertyValue('--color-' + name).trim();
                const colors = { down: color('crit'), degraded: color('warn') };
                const axis = { stroke: color('muted'), grid: { show: false }, ticks: { show: false } };
                const rem = parseFloat(cs.fontSize);
                const font = 0.75 * rem + 'px ' + cs.getPropertyValue('--font-sans').trim();
                const top = incidents.length ? 2.75 * rem : 0.75 * rem;

                // From a time to another, or to at least width pixels after it.
                const fill = (u, from, to, width, status, alpha) => {
                    const { ctx, bbox } = u;
                    const left = Math.max(bbox.left, u.valToPos(from, 'x', true));
                    const right = Math.min(bbox.left + bbox.width, Math.max(left + width * uPlot.pxRatio, u.valToPos(to, 'x', true)));
                    ctx.save();
                    ctx.globalAlpha = alpha;
                    ctx.fillStyle = colors[status];
                    ctx.fillRect(left, bbox.top, right - left, bbox.height);
                    ctx.restore();
                };
                const drawProblems = u => {
                    for (const incident of incidents) {
                        fill(u, incident.start, incident.end ?? loadedAt, 3, incident.status, 0.22);
                        if (incident.start >= timeRange[0]) fill(u, incident.start, incident.start, 1, incident.status, 1);
                    }
                    // Mark an observation, not an invented outage span.
                    for (const point of points) {
                        if (colors[point.s] && !during(point.ts)) fill(u, point.ts, point.ts, 2, point.s, 0.3);
                    }
                };
                const drawLimit = u => {
                    if (!showLimit) return;
                    const { ctx, bbox } = u;
                    const y = Math.round(u.valToPos(limit, 'y', true));
                    ctx.save();
                    ctx.strokeStyle = ctx.fillStyle = axis.stroke;
                    ctx.lineWidth = uPlot.pxRatio;
                    ctx.setLineDash([4 * uPlot.pxRatio, 4 * uPlot.pxRatio]);
                    ctx.beginPath();
                    ctx.moveTo(bbox.left, y);
                    ctx.lineTo(bbox.left + bbox.width, y);
                    ctx.stroke();
                    ctx.font = u.axes[1].font[0];
                    ctx.textAlign = 'left';
                    ctx.textBaseline = 'bottom';
                    ctx.fillText('Limit ' + milliseconds(limit), bbox.left, y - 4 * uPlot.pxRatio);
                    ctx.restore();
                };
                const moveTip = u => {
                    const idx = u.cursor.idx;
                    if (idx == null) { tip.hidden = true; return; }
                    const point = points[idx];
                    const incident = during(point.ts);
                    const [date, value, status, period] = tip.children;
                    date.textContent = formatTime(new Date(point.ts * 1000), 'second');
                    value.textContent = point.s === 'down' && !point.rt ? 'No response' : milliseconds(point.rt);
                    status.textContent = STATUS_LABELS[point.s] || 'Unknown';
                    status.dataset.status = point.s;
                    period.textContent = incident ? 'Incident ' + this.period(incident) : '';
                    tip.hidden = false;
                    const x = u.over.offsetLeft + u.valToPos(point.ts, 'x');
                    const left = x + 12 + tip.offsetWidth > el.clientWidth ? x - tip.offsetWidth - 12 : x + 12;
                    tip.style.left = Math.max(0, left) + 'px';
                    tip.style.top = top + 8 + 'px';
                };

                this.chart = new uPlot({
                    width: el.clientWidth, height: el.clientHeight,
                    tzDate: seconds => preferences.get('times') === 'utc' ? uPlot.tzDate(new Date(seconds * 1000), 'Etc/UTC') : new Date(seconds * 1000),
                    cursor: { show: true, y: false, drag: { x: false, y: false } },
                    select: { show: false }, legend: { show: false },
                    padding: [top, 0.5 * rem, 0, 0],
                    scales: { x: { range: () => timeRange }, y: { range: () => [0, steps.at(-1)] } },
                    axes: [
                        { ...axis, font, gap: 8, size: 2 * rem, space: 4.5 * rem, values: timeLabels },
                        {
                            ...axis, font, gap: 10, size: 4 * rem, splits: () => steps, grid: { stroke: color('line'), width: 1 },
                            values: (u, splits) => splits.map((v, i) => i === splits.length - 1 ? milliseconds(v) : number.format(v)),
                        },
                    ],
                    series: [
                        {},
                        { label: 'Response time', stroke: color('brand'), width: 1.5, points: { show: ts.length < 30, size: 5 } },
                    ],
                    hooks: { drawClear: [drawProblems], drawAxes: [drawLimit], draw: [u => this.placeLabels(u)], setCursor: [moveTip] },
                }, [ts, rt], el);
            },
            resizeObs: null,
            preferencesHandler: null,
            refreshHandler: null,
            init() {
                this.chartUrl = this.$el.dataset.chartUrl;
                this.fetchData();
                this.resizeObs = new ResizeObserver(() => {
                    const el = this.$refs.chart;
                    if (this.chart && el) this.chart.setSize({ width: el.clientWidth, height: el.clientHeight });
                });
                this.$nextTick(() => { if (this.$refs.chart) this.resizeObs.observe(this.$refs.chart); });
                this.preferencesHandler = () => this.render();
                window.addEventListener('preferences-changed', this.preferencesHandler);
                this.refreshHandler = event => {
                    if (event.target.id === 'monitor-detail' && this.$el.isConnected) this.fetchData();
                };
                document.addEventListener('htmx:afterSettle', this.refreshHandler);
            },
            destroy() {
                this.destroyed = true;
                if (this.request) this.request.abort();
                if (this.resizeObs) this.resizeObs.disconnect();
                if (this.chart) this.chart.destroy();
                window.removeEventListener('preferences-changed', this.preferencesHandler);
                document.removeEventListener('htmx:afterSettle', this.refreshHandler);
            }
        };
    }

    document.addEventListener('alpine:init', () => Alpine.data('monitorChart', monitorChart));
})();
