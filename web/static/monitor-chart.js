// The response time chart on a monitor's page.
(function () {
    'use strict';

    const SPANS = { '1h': 3600, '6h': 6 * 3600, '24h': 86400, '7d': 7 * 86400, '30d': 30 * 86400 };
    const STATUS_LABELS = { up: 'Up', down: 'Down', degraded: 'Degraded' };

    // Derives translucent chart fills from the theme tokens.
    function withAlpha(color, a) {
        const c = document.createElement('canvas').getContext('2d');
        c.fillStyle = color;
        const hex = c.fillStyle;
        if (hex[0] !== '#') return color;
        const n = parseInt(hex.slice(1), 16);
        return 'rgba(' + ((n >> 16) & 255) + ',' + ((n >> 8) & 255) + ',' + (n & 255) + ',' + a + ')';
    }

    // Axis labels: the time of day, or the date at midnight and for longer steps.
    function timeLabels(u, splits, axis, space, step) {
        return splits.map(seconds => {
            const date = new Date(seconds * 1000);
            const clock = formatTime(date, 'clock');
            return step >= 86400 || clock === '00:00' ? formatTime(date, 'day') : clock;
        });
    }

    function monitorChart() {
        return {
            range: '24h',
            loading: true,
            chart: null,
            points: [],
            chartUrl: '',
            loadedRange: '',
            loadedAt: 0,
            error: '',
            request: null,
            destroyed: false,
            get summary() {
                const failed = this.points.filter(p => p.s === 'down').length;
                const degraded = this.points.filter(p => p.s === 'degraded').length;
                return 'Response time for ' + this.loadedRange + ': ' + this.points.length +
                    ' data points, ' + failed + ' down points, ' + degraded + ' degraded points.';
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
            render() {
                const el = this.$refs.chart;
                const tip = this.$refs.tooltip;
                if (!el || this.destroyed) return;
                if (this.chart) { this.chart.destroy(); this.chart = null; }
                if (tip) tip.hidden = true;
                if (!this.points.length) return;
                const ts = this.points.map(p => p.ts);
                const rt = this.points.map(p => p.rt);
                const statuses = this.points.map(p => p.s);
                const timeRange = [this.loadedAt - SPANS[this.loadedRange], this.loadedAt];
                const sparse = ts.length < 30;
                const tipDate = tip ? tip.querySelector('.tip-date') : null;
                const tipVal = tip ? tip.querySelector('.tip-value') : null;
                const tipSt = tip ? tip.querySelector('.tip-status') : null;
                const cs = getComputedStyle(document.documentElement);
                const axisColor = cs.getPropertyValue('--color-muted').trim();
                const gridColor = cs.getPropertyValue('--color-line').trim();
                const lineColor = cs.getPropertyValue('--color-chart-line').trim();
                const marks = {
                    down: cs.getPropertyValue('--fill-crit').trim(),
                    degraded: cs.getPropertyValue('--fill-warn').trim(),
                };
                const rem = parseFloat(cs.fontSize);
                const height = 13.75 * rem;
                const font = 0.6875 * rem + 'px ' + cs.getPropertyValue('--font-mono').trim();
                const opts = {
                    width: el.clientWidth, height,
                    tzDate: seconds => preferences.get('times') === 'utc' ? uPlot.tzDate(new Date(seconds * 1000), 'Etc/UTC') : new Date(seconds * 1000),
                    cursor: { show: true, drag: { x: false, y: false } },
                    select: { show: false }, legend: { show: false },
                    padding: [12, 1.5 * rem, 0, 0],
                    scales: { x: { range: () => timeRange }, y: { range: (u, min, max) => [0, max * 1.15 || 1] } },
                    axes: [
                        { stroke: axisColor, grid: { stroke: gridColor, width: 1 }, ticks: { stroke: gridColor, width: 1 }, font, gap: 6, space: 4.5 * rem, values: timeLabels },
                        { size: 4 * rem, stroke: axisColor, grid: { stroke: gridColor, width: 1 }, ticks: { stroke: gridColor, width: 1 }, font, gap: 6, values: (u, vals) => vals.map(v => v + 'ms') }
                    ],
                    series: [
                        {},
                        { label: 'Response time', stroke: lineColor, width: 1.5, fill: withAlpha(lineColor, 0.1), points: { show: sparse, size: 5 } }
                    ],
                    hooks: {
                        draw: [(u) => {
                            const ctx = u.ctx;
                            const { top, height } = u.bbox;
                            for (let i = 0; i < statuses.length; i++) {
                                if (!marks[statuses[i]]) continue;
                                const x = Math.round(u.valToPos(ts[i], 'x', true));
                                ctx.save();
                                ctx.globalAlpha = 0.3;
                                ctx.fillStyle = marks[statuses[i]];
                                // Mark an observation, not an invented outage span.
                                const bw = 2 * uPlot.pxRatio;
                                ctx.fillRect(x - bw / 2, top, bw, height);
                                ctx.restore();
                            }
                        }],
                        setCursor: [(u) => {
                            if (!tip) return;
                            const idx = u.cursor.idx;
                            if (idx == null) { tip.hidden = true; return; }
                            if (tipDate) tipDate.textContent = formatTime(new Date(ts[idx] * 1000), 'second');
                            if (tipVal) tipVal.textContent = rt[idx] + 'ms';
                            if (tipSt) { tipSt.textContent = STATUS_LABELS[statuses[idx]] || 'Unknown'; tipSt.dataset.status = statuses[idx]; }
                            tip.hidden = false;
                            const cx = u.valToPos(ts[idx], 'x');
                            const tipW = tip.offsetWidth;
                            let lx = cx + 12;
                            if (lx + tipW > el.clientWidth) lx = cx - tipW - 12;
                            tip.style.left = Math.max(0, lx) + 'px';
                            tip.style.top = '8px';
                        }]
                    }
                };
                this.chart = new uPlot(opts, [ts, rt], el);
            },
            resizeObs: null,
            preferencesHandler: null,
            refreshHandler: null,
            init() {
                this.chartUrl = this.$el.dataset.chartUrl;
                this.fetchData();
                this.resizeObs = new ResizeObserver(() => {
                    if (this.chart && this.$refs.chart) this.chart.setSize({ width: this.$refs.chart.clientWidth, height: this.chart.height });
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
