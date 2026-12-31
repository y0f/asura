// Forms: the save bar, the reason a form came back and the monitor pickers.
(function () {
    'use strict';

    // The link that a click would open in place of this page, if any.
    function linkAway(event) {
        if (event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return null;
        const link = event.target.closest('a[href]');
        if (!link || link.target === '_blank' || link.hasAttribute('download')) return null;
        const samePage = link.href.split('#')[0] === location.href.split('#')[0];
        return samePage && link.hash ? null : link;
    }

    // Shows "Unsaved changes" and asks before they are lost. Only the browser
    // can ask when the tab closes or reloads.
    function saveBar() {
        return {
            dirty: false,
            stuck: false,
            init() {
                const form = this.$root.closest('form');
                const rejected = form.querySelector('#form-error') !== null;
                const bar = this.$root;
                this.listeners = new AbortController();
                const options = { signal: this.listeners.signal };
                let saved = '';
                let leaving = false;
                const ask = leave => this.$dispatch('confirm', {
                    title: 'Leave without saving?',
                    message: 'Your changes on this page will be lost.',
                    action: 'Leave',
                    cancel: 'Stay',
                    onConfirm: () => {
                        leaving = true;
                        leave();
                    },
                });
                const check = () => this.$nextTick(() => { this.dirty = formState(form) !== saved; });

                // Other components on the form set their fields first.
                setTimeout(() => {
                    if (!rejected) saved = formState(form);
                    this.dirty = rejected;
                    for (const type of ['input', 'change', 'click']) form.addEventListener(type, check, options);
                });
                // The confirmation dialog has said so itself.
                document.addEventListener('submit', event => {
                    if (event.defaultPrevented) return;
                    if (!this.dirty || leaving || event.target === form || event.target.closest('[role="alertdialog"]')) {
                        leaving = true;
                        return;
                    }
                    event.preventDefault();
                    ask(() => event.target.requestSubmit(event.submitter));
                }, options);
                window.addEventListener('pageshow', () => { leaving = false; }, options);
                form.addEventListener('focusin', event => revealField(event.target, bar), options);
                this.observer = new IntersectionObserver(([entry]) => { this.stuck = entry.intersectionRatio < 1; }, { rootMargin: '0px 0px -1px', threshold: 1 });
                this.observer.observe(bar);
                window.addEventListener('beforeunload', event => {
                    if (this.dirty && !leaving) event.preventDefault();
                }, options);
                document.addEventListener('click', event => {
                    const link = linkAway(event);
                    if (!link || !this.dirty || leaving) return;
                    event.preventDefault();
                    event.stopPropagation();
                    ask(() => link.click());
                }, { ...options, capture: true });
            },
            destroy() {
                this.listeners.abort();
                this.observer.disconnect();
            },
        };
    }

    // Keeps a focused field clear of the sticky save bar.
    function revealField(field, bar) {
        if (!field.matches('input, select, textarea')) return;
        requestAnimationFrame(() => {
            const box = field.getBoundingClientRect();
            const top = bar.getBoundingClientRect().top;
            if (box.bottom > top && box.top < top) window.scrollBy({ top: box.bottom - top + 16, behavior: 'instant' });
        });
    }

    // Two editors of the same settings, as a form and as JSON. flag is the
    // boolean that shows the second. Each keeps what is typed in it, but only
    // the one on screen is saved.
    function editorSwitch() {
        return {
            edited: {},
            editorChanged(flag) { this.edited[flag + this[flag]] = true; },
            switchEditor(flag) {
                const toggle = () => { this[flag] = !this[flag]; };
                if (!this.edited[flag + this[flag]]) return toggle();
                this.$dispatch('confirm', {
                    title: this[flag] ? 'Use the form?' : 'Edit as JSON?',
                    message: 'Your changes here are not carried over, and are only saved when you switch back.',
                    action: 'Switch',
                    cancel: 'Keep editing',
                    onConfirm: toggle,
                });
            },
        };
    }

    // Puts the reason that a form came back at the field at fault.
    function formError() {
        const { field: name, removals } = this.$el.dataset;
        let field, hint;

        return {
            mark() {
                const named = this.$root.closest('form').elements[name];
                field = named instanceof HTMLElement ? named : null;
                if (field) {
                    hint = field.getAttribute('aria-describedby');
                    field.closest('.field')?.append(this.$root);
                    field.setAttribute('aria-invalid', 'true');
                    field.setAttribute('aria-describedby', hint ? `${hint} ${this.$root.id}` : this.$root.id);
                }
                for (const key of JSON.parse(removals ?? null) ?? []) {
                    const box = this.$root.closest('form').querySelector(`[name="clear_secrets"][value="${CSS.escape(key)}"]`);
                    if (box) box.checked = true;
                }
                // A dialog focuses its field itself when it opens.
                if (!this.$root.closest('dialog')) this.$nextTick(() => (field ?? this.$root).focus());
            },
            unmark() {
                field?.removeAttribute('aria-invalid');
                if (hint) field.setAttribute('aria-describedby', hint);
                else field?.removeAttribute('aria-describedby');
            },
        };
    }

    const byName = monitors => [...monitors].sort((a, b) => a.name.localeCompare(b.name));

    // Chooses monitors from a long list. shown holds the chosen ones in order.
    function picker(monitors) {
        return {
            shown: [],
            hidden: byName(monitors),
            filter: '',
            limit: 10,
            arrange: list => list,
            // A monitor that is not in the list stays chosen.
            choose(ids) {
                this.shown = ids.map(id => monitors.find(monitor => monitor.id === id) ?? { id, name: `Monitor #${id}` });
                this.hidden = byName(monitors.filter(monitor => !ids.includes(monitor.id)));
                this.filter = '';
            },
            matches() {
                const text = this.filter.trim().toLowerCase();
                return this.hidden.filter(monitor => monitor.name.toLowerCase().includes(text));
            },
            show(monitor, button) {
                const next = button.closest('.picker-row').nextElementSibling?.querySelector('[data-add]') ?? this.$refs.filter;
                this.hidden = this.hidden.filter(other => other.id !== monitor.id);
                this.shown = this.arrange([...this.shown, monitor]);
                this.$nextTick(() => next.focus());
            },
            hide(monitor) {
                // The row that this runs in is gone by the next tick, and its
                // refs with it.
                const { filter } = this.$refs;
                this.shown = this.shown.filter(other => other.id !== monitor.id);
                this.hidden = byName([...this.hidden, monitor]);
                this.$nextTick(() => filter.focus());
            },
        };
    }

    function monitorPicker() {
        return picker(JSON.parse(this.$el.dataset.monitors));
    }

    function subscriberList() {
        return picker(JSON.parse(this.$el.dataset.subscribers));
    }

    // The monitors on a status page, kept in display order: groups in the order
    // of their first monitor.
    function statusMonitors() {
        const monitors = JSON.parse(this.$el.dataset.monitors);

        return {
            ...picker(monitors.filter(monitor => !monitor.shown)),
            shown: inGroups(monitors.filter(monitor => monitor.shown)),
            arrange: inGroups,
            get groups() { return [...new Set(this.shown.map(monitor => monitor.group))].filter(Boolean); },
            startsGroup(index) {
                return this.groups.length > 0 && this.shown[index].group !== this.shown[index - 1]?.group;
            },
            // Moves a monitor within its group, or its whole group past the next.
            move(monitor, step, button) {
                const index = this.shown.findIndex(other => other.id === monitor.id);
                const other = this.shown[index + step];
                if (!other) return;
                if (other.group === monitor.group) {
                    const list = [...this.shown];
                    [list[index], list[index + step]] = [list[index + step], list[index]];
                    this.shown = list;
                } else {
                    const names = [...new Set(this.shown.map(each => each.group))];
                    const at = names.indexOf(monitor.group);
                    [names[at], names[at + step]] = [names[at + step], names[at]];
                    this.shown = names.flatMap(name => this.shown.filter(each => each.group === name));
                }
                // At either end the button is disabled and cannot keep the focus.
                this.$nextTick(() => (button.disabled ? button.parentElement.querySelector(':enabled') : button).focus());
            },
            regroup(input) {
                this.shown = inGroups(this.shown);
                this.$nextTick(() => { if (document.activeElement === document.body) input.focus(); });
            },
        };
    }

    function inGroups(monitors) {
        return [...Map.groupBy(monitors, monitor => monitor.group).values()].flat();
    }

    window.editorSwitch = editorSwitch;
    document.addEventListener('alpine:init', () => {
        Alpine.data('saveBar', saveBar);
        Alpine.data('formError', formError);
        Alpine.data('monitorPicker', monitorPicker);
        Alpine.data('statusMonitors', statusMonitors);
        Alpine.data('subscriberList', subscriberList);
    });
})();
