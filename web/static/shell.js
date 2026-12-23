// App shell: sidebar, command palette, and the state that has to follow
// hx-boost navigation because only #content is swapped.
(function () {
    'use strict';

    const MOBILE = '(max-width: 767px)';
    const FOCUSABLE = 'a[href], button, input, select, textarea, [tabindex="0"]';

    // The preferences as reactive Alpine properties, assignable from x-model.
    function preferenceStore() {
        const read = () => Object.fromEntries(preferences.names.map(name => [name, preferences.get(name)]));
        const state = Alpine.reactive(read());
        window.addEventListener('preferences-changed', () => Object.assign(state, read()));
        const store = { reset: preferences.reset };
        for (const name of preferences.names) {
            Object.defineProperty(store, name, {
                enumerable: true,
                get: () => state[name],
                set: value => preferences.set(name, value),
            });
        }
        return store;
    }

    function dialogIsOpen() {
        return document.querySelector('dialog[open]') !== null;
    }

    function shell() {
        const mobileQuery = window.matchMedia(MOBILE);

        return {
            nav: false,
            navOpener: null,
            mobile: mobileQuery.matches,
            ready: false,
            listeners: null,
            get collapsed() { return this.$store.preferences.sidebar === 'collapsed'; },
            get navCollapsed() { return !this.mobile && this.collapsed; },

            init() {
                this.listeners = new AbortController();
                const options = { signal: this.listeners.signal };
                mobileQuery.addEventListener('change', () => this.syncViewport(), options);
                this.$watch('nav', open => this.syncNav(open));
                // Enable the sidebar transition only after its first paint.
                requestAnimationFrame(() => requestAnimationFrame(() => { this.ready = true; }));
            },
            destroy() {
                this.listeners.abort();
                document.documentElement.classList.remove('nav-open');
            },

            syncViewport() {
                this.mobile = mobileQuery.matches;
                if (!this.mobile) {
                    this.nav = false;
                } else if (this.$refs.sidebar.contains(document.activeElement)) {
                    this.$nextTick(() => this.$refs.navOpen.focus());
                }
            },
            openNav(opener) {
                this.navOpener = opener;
                this.nav = true;
            },
            closeNav() {
                if (!dialogIsOpen()) this.nav = false;
            },
            syncNav(open) {
                const drawer = this.mobile && open;
                document.documentElement.classList.toggle('nav-open', drawer);
                this.$nextTick(() => {
                    if (drawer) this.$refs.navClose.focus();
                    else this.restoreNavFocus();
                });
            },
            restoreNavFocus() {
                if (dialogIsOpen()) return;
                if (this.mobile) {
                    if (this.navOpener?.checkVisibility()) this.navOpener.focus({ preventScroll: true });
                } else if (!document.activeElement.checkVisibility()) {
                    this.$refs.sidebar.querySelector('[aria-current="page"]')?.focus({ preventScroll: true });
                }
            },
            trapNav(event) {
                if (!this.mobile || !this.nav || dialogIsOpen()) return;
                const controls = [...this.$refs.sidebar.querySelectorAll(FOCUSABLE)].filter(el => !el.disabled && el.checkVisibility());
                const first = controls[0];
                const last = controls[controls.length - 1];
                if (event.shiftKey && document.activeElement === first) {
                    event.preventDefault();
                    last.focus();
                } else if (!event.shiftKey && document.activeElement === last) {
                    event.preventDefault();
                    first.focus();
                }
            },
            openSearch() {
                this.nav = false;
                this.$nextTick(() => {
                    if (this.mobile) this.$refs.navOpen.focus();
                    this.$dispatch('cmdk-open');
                });
            },

            toggleCollapse() {
                this.$store.preferences.sidebar = this.collapsed ? 'expanded' : 'collapsed';
            },

            // Opens the shared confirmation for a control carrying it as data-*.
            confirmPost(control) {
                const { url, title, message, action } = control.dataset;
                this.$dispatch('confirm', { url, title, message, action });
            },
        };
    }

    function accountMenu() {
        return {
            open: false,
            close(event) {
                if (!this.open) return;
                event.stopPropagation();
                event.preventDefault();
                this.open = false;
                this.$refs.accountButton.focus();
            },
            closeOnBlur(event) {
                // Nothing gets the focus when text in the menu is pressed.
                if (event.relatedTarget && !this.$root.contains(event.relatedTarget)) this.open = false;
            },
        };
    }

    // The palette's options live in the DOM: a static list that is filtered
    // here and a region that htmx fills with the server's matches.
    function commandPalette() {
        return {
            open: false,
            query: '',
            searching: false,
            failed: false,
            active: null,
            activeId: null,

            hotkey(event) {
                const slash = event.key === '/' && !event.target.closest('input, textarea, select, [contenteditable]');
                const combination = event.key.toLowerCase() === 'k' && (event.metaKey || event.ctrlKey);
                if (!slash && !combination) return;
                if (!this.open && dialogIsOpen()) return;
                event.preventDefault();
                if (this.open) this.open = false;
                else this.show();
            },
            show() {
                this.query = '';
                this.$refs.results.replaceChildren();
                this.filter();
                this.open = true;
            },
            filter() {
                const query = this.query.trim().toLowerCase();
                this.searching = query.length > 1;
                this.failed = false;
                for (const option of this.$refs.local.children) option.hidden = !option.textContent.toLowerCase().includes(query);
                this.select(null);
                this.refresh();
            },
            // failed is undefined for a request that a later one replaced.
            settle(failed) {
                if (failed === undefined) return;
                this.searching = false;
                this.failed = failed;
                if (this.failed) this.$refs.results.replaceChildren();
                this.refresh();
            },
            options() {
                return [...this.$refs.list.querySelectorAll('[role="option"]:not([hidden])')];
            },
            // Keeps the selection while new results arrive, or takes the first.
            refresh() {
                const options = this.options();
                this.select(options.find(option => option === this.active) ?? options[0]);
            },
            select(option) {
                if (option === this.active) return;
                this.active?.setAttribute('aria-selected', 'false');
                option?.setAttribute('aria-selected', 'true');
                this.active = option ?? null;
                this.activeId = option?.id ?? null;
            },
            move(step) {
                const options = this.options();
                if (!options.length) return;
                this.select(options[(options.indexOf(this.active) + step + options.length) % options.length]);
                this.active.scrollIntoView({ block: 'nearest' });
            },
            run() { this.active?.click(); },
        };
    }

    document.addEventListener('alpine:init', () => {
        Alpine.store('preferences', preferenceStore());
        Alpine.data('shell', shell);
        Alpine.data('accountMenu', accountMenu);
        Alpine.data('commandPalette', commandPalette);
    });

    function syncTitle() {
        const title = document.getElementById('content')?.dataset.title;
        if (!title) return;
        document.title = title + ' · Asura';
        document.getElementById('page-title').textContent = title;
    }

    function syncActiveLink() {
        const path = location.pathname;
        let match = null;
        let length = 0;
        for (const link of document.querySelectorAll('#sidenav .nav-link')) {
            link.removeAttribute('aria-current');
            const target = new URL(link.href).pathname;
            const matches = path === target || path.startsWith(target.endsWith('/') ? target : target + '/');
            const isHome = link.dataset.navKey === 'dashboard';
            if (matches && (!isHome || path === target) && target.length > length) {
                match = link;
                length = target.length;
            }
        }
        match?.setAttribute('aria-current', 'page');
    }

    function syncShell() {
        syncTitle();
        syncActiveLink();
    }

    // A live refresh replaces a region. The focused control and the opened
    // details are found again in the new copy by what they say and do, and by
    // their place among those that match.
    let replaced = null;

    const signature = element => [
        element.tagName, element.id, element.name, element.getAttribute('href'), element.getAttribute('aria-label'),
        element.dataset.id, element.form?.getAttribute('action'), element.matches('button, details') && element.firstElementChild?.textContent,
    ].join('|');

    function place(region, element) {
        const key = signature(element);
        return { tag: element.tagName, key, index: matches(region, element.tagName, key).indexOf(element) };
    }

    function matches(region, tag, key) {
        return [...region.getElementsByTagName(tag)].filter(element => signature(element) === key);
    }

    function remember(region) {
        const active = document.activeElement;
        return {
            id: region.id,
            y: window.scrollY,
            focus: region !== active && region.contains(active) ? place(region, active) : null,
            open: [...region.querySelectorAll('details[open]')].map(details => ({ ...place(region, details), scrollTop: details.lastElementChild.scrollTop })),
        };
    }

    function restore(region, { y, focus, open }) {
        const find = ({ tag, key, index }) => matches(region, tag, key)[index];
        for (const saved of open) {
            const details = find(saved);
            if (!details) continue;
            details.open = true;
            details.lastElementChild.scrollTop = saved.scrollTop;
        }
        // The page was shorter while they were closed, which can move it.
        if (open.length) window.scrollTo({ top: y, behavior: 'instant' });
        if (focus && document.activeElement === document.body) find(focus)?.focus({ preventScroll: true });
    }

    // A page that could not be fetched opens the plain way, so that the visitor
    // sees the error page or the browser's own.
    for (const failure of ['htmx:responseError', 'htmx:sendError']) {
        document.addEventListener(failure, ({ detail }) => {
            if (detail.target?.id === 'content') window.location.assign(detail.pathInfo.requestPath);
        });
    }

    // A response without the region that it should replace, such as the list a
    // deleted object leads to, opens as a page of its own.
    document.addEventListener('htmx:beforeSwap', event => {
        const { elt, target, shouldSwap, serverResponse, pathInfo } = event.detail;
        if (!target || !shouldSwap) return;
        const wanted = elt.closest('[hx-select]')?.getAttribute('hx-select').slice(1);
        if (wanted && !serverResponse.includes(`id="${wanted}"`)) {
            event.detail.shouldSwap = false;
            if (wanted === 'content') window.location.assign(pathInfo.requestPath);
            else window.location.reload();
            return;
        }
        if (target.id === 'content') {
            document.querySelectorAll('dialog[open]').forEach(dialog => dialog.close());
        } else if (target.matches('[x-bind="region"]')) {
            replaced = remember(target);
        }
    });

    document.addEventListener('htmx:afterSettle', syncShell);
    document.addEventListener('htmx:afterSwap', event => {
        if (event.target.id !== replaced?.id) return;
        restore(event.target, replaced);
        replaced = null;
    });

    document.addEventListener('htmx:historyRestore', syncShell);

    // Full page loads keep the sidebar where it was scrolled to.
    function persistNavScroll() {
        const KEY = 'sidenav.scroll';
        const nav = document.getElementById('sidenav');
        if (!nav) return;
        let timer;
        try { nav.scrollTop = Number(sessionStorage.getItem(KEY)) || 0; } catch { return; }
        nav.addEventListener('scroll', () => {
            clearTimeout(timer);
            timer = setTimeout(() => {
                try { sessionStorage.setItem(KEY, String(nav.scrollTop)); } catch { /* The scroll position is optional. */ }
            }, 100);
        }, { passive: true });
    }

    persistNavScroll();
})();
