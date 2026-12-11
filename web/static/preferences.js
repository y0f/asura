// Appearance preferences, kept per browser. This file is a blocking script in
// <head>, so it applies them to <html> before the first paint. Everything else
// reads or changes them through window.preferences and listens for the
// preferences-changed event.
(function () {
    'use strict';

    const STORAGE_KEY = 'asura.preferences';
    const root = document.documentElement;
    const systemDark = window.matchMedia('(prefers-color-scheme: dark)');

    const oneOf = (...values) => ({ fallback: values[0], valid: value => values.includes(value) });

    // The only list of preferences, their allowed values and their defaults.
    // colors holds the custom theme: sidebar, selected, accent, background.
    const PREFERENCES = {
        theme: oneOf('dark', 'light', 'system', 'custom'),
        colors: {
            fallback: '#181818,#242424,#005fcc,#101010',
            valid: value => /^#[0-9a-f]{6}(,#[0-9a-f]{6}){3}$/i.test(value),
        },
        scale: oneOf('100', '80', '90', '110'),
        width: oneOf('centered', 'full'),
        nav: oneOf('floating', 'docked'),
        sidebar: oneOf('expanded', 'collapsed'),
        times: oneOf('local', 'utc'),
    };

    function sanitize(stored) {
        const clean = {};
        for (const [name, { fallback, valid }] of Object.entries(PREFERENCES)) {
            clean[name] = valid(stored?.[name]) ? stored[name] : fallback;
        }
        return clean;
    }

    function load() {
        try {
            const saved = localStorage.getItem(STORAGE_KEY);
            if (saved !== null) return sanitize(JSON.parse(saved));
            return migrate();
        } catch {
            return sanitize(null);
        }
    }

    // Before 4.0 the theme and the collapsed sidebar had a key each.
    function migrate() {
        const migrated = sanitize({
            theme: localStorage.getItem('theme'),
            sidebar: localStorage.getItem('navc') === '1' ? 'collapsed' : 'expanded',
        });
        localStorage.setItem(STORAGE_KEY, JSON.stringify(migrated));
        localStorage.removeItem('theme');
        localStorage.removeItem('navc');
        return migrated;
    }

    function save() {
        try { localStorage.setItem(STORAGE_KEY, JSON.stringify(current)); } catch { /* They last for this page. */ }
    }

    function channels(hex) {
        return [1, 3, 5].map(start => parseInt(hex.slice(start, start + 2), 16));
    }

    function mix(hex, other, amount) {
        const target = channels(other);
        return '#' + channels(hex).map((value, i) => Math.round(value + (target[i] - value) * amount).toString(16).padStart(2, '0')).join('');
    }

    function luminance(hex) {
        const [r, g, b] = channels(hex).map(value => {
            const c = value / 255;
            return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
        });
        return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    }

    function contrast(a, b) {
        const [dark, light] = [luminance(a), luminance(b)].sort((x, y) => x - y);
        return (light + 0.05) / (dark + 0.05);
    }

    // Moves a colour toward another until it passes the test.
    function shift(hex, toward, passes) {
        let step = 0;
        while (step < 20 && !passes(mix(hex, toward, step / 20))) step++;
        return mix(hex, toward, step / 20);
    }

    // tokens.css derives the whole custom theme from these variables. The
    // surfaces stay dark or light enough for text and status colours, and the
    // accent gets a variant that is readable as text on all of them.
    function applyColors(code) {
        const [sidebar, selected, accent, background] = code.split(',');
        const dark = luminance(background) < 0.18;
        const [ink, paper] = dark ? ['#ffffff', '#000000'] : ['#000000', '#ffffff'];
        const surface = color => shift(color, paper, c => (dark ? luminance(c) <= 0.04 : luminance(c) >= 0.72));
        const surfaces = [sidebar, selected, background].map(surface);
        const variables = {
            sidebar: surfaces[0],
            selected: surfaces[1],
            background: surfaces[2],
            accent,
            'accent-text': shift(accent, ink, c => surfaces.every(s => contrast(c, s) >= 4.6)),
            'on-accent': contrast(accent, '#ffffff') >= 4.5 ? '#ffffff' : '#000000',
        };
        for (const [name, value] of Object.entries(variables)) root.style.setProperty('--theme-' + name, value);
        root.dataset.scheme = dark ? 'dark' : 'light';
    }

    function apply() {
        const { theme, colors, ...attributes } = current;
        Object.assign(root.dataset, attributes);
        root.dataset.theme = theme === 'system' ? (systemDark.matches ? 'dark' : 'light') : theme;
        if (theme === 'custom') applyColors(colors);
        else delete root.dataset.scheme;
        syncBrowserChrome();
    }

    // The stylesheet knows the page colour, so this waits until it has loaded.
    function syncBrowserChrome() {
        const meta = document.querySelector('meta[name="theme-color"]');
        if (meta && document.readyState !== 'loading') meta.content = getComputedStyle(root).getPropertyValue('--color-surface').trim();
    }

    function update() {
        apply();
        window.dispatchEvent(new Event('preferences-changed'));
    }

    let current = load();
    apply();

    document.addEventListener('DOMContentLoaded', syncBrowserChrome);
    systemDark.addEventListener('change', () => { if (current.theme === 'system') update(); });
    window.addEventListener('storage', event => {
        if (event.key !== null && event.key !== STORAGE_KEY) return;
        current = load();
        update();
    });

    window.preferences = {
        names: Object.keys(PREFERENCES),
        get: name => current[name],
        // Returns false, changing nothing, when the value is not allowed.
        set(name, value) {
            if (!PREFERENCES[name].valid(value)) return false;
            current[name] = value;
            save();
            update();
            return true;
        },
        reset() {
            current = sanitize(null);
            save();
            update();
        },
    };
})();
