// Shared Alpine behaviour: dialogs, confirmations, toasts, live regions.
(function () {
    'use strict';

    const FIELDS = 'input:not([type=hidden]):not(:disabled), select:not(:disabled), textarea:not(:disabled)';
    const CONTROLS = 'a[href], button, input, select, textarea, [tabindex]';

    // Native dialogs already make the page inert and restore focus, but some
    // browsers let Tab leave for their own toolbar at either end.
    function cycleTab(dialog, event) {
        const controls = [...dialog.querySelectorAll(CONTROLS)].filter(el => !el.matches(':disabled') && el.tabIndex >= 0 && el.checkVisibility());
        const first = controls[0];
        const last = controls[controls.length - 1];
        if (!first) {
            event.preventDefault();
        } else if (event.shiftKey && document.activeElement === first) {
            event.preventDefault();
            last.focus();
        } else if (!event.shiftKey && document.activeElement === last) {
            event.preventDefault();
            first.focus();
        }
    }

    // What a form would submit, to tell whether it was changed.
    function formState(form) {
        return JSON.stringify([...new FormData(form)].map(([name, value]) => [name, value.name ?? value]));
    }

    function isOutside(dialog, event) {
        const box = dialog.getBoundingClientRect();
        return event.clientX < box.left || event.clientX > box.right || event.clientY < box.top || event.clientY > box.bottom;
    }

    // x-dialog="state" ties a <dialog> to an assignable boolean: it opens and
    // closes with the state. Escape, a backdrop press or a [data-dismiss]
    // button sets it to false, but a changed form asks first.
    function dialogDirective(dialog, { expression }, { effect, evaluate, evaluateLater, cleanup }) {
        const readState = evaluateLater(expression);
        const dismiss = () => evaluate(`${expression} = false`);
        const state = () => {
            const form = dialog.querySelector('form');
            return form ? formState(form) : '';
        };
        let shown = false;
        let submitted = false;
        let opened = '';
        const changed = () => shown && !submitted && state() !== opened;
        const leave = () => {
            if (!changed()) return dismiss();
            dialog.dispatchEvent(new CustomEvent('confirm', {
                bubbles: true,
                detail: {
                    title: 'Discard your changes?',
                    message: 'What you entered will be lost.',
                    action: 'Discard',
                    cancel: 'Keep editing',
                    onConfirm: dismiss,
                },
            }));
        };
        const listeners = new AbortController();
        const on = (type, handler) => dialog.addEventListener(type, handler, { signal: listeners.signal });

        on('cancel', event => {
            // One that cannot be prevented is followed by close.
            if (event.target !== dialog || !event.cancelable) return;
            event.preventDefault();
            leave();
        });
        // A browser closes the dialog itself when Escape is pressed again.
        on('close', () => {
            if (dialog.open || !shown) return;
            if (changed()) dialog.showModal();
            leave();
        });
        on('mousedown', event => {
            if (event.target !== dialog || !isOutside(dialog, event)) return;
            event.preventDefault(); // it would take the focus from the question
            leave();
        });
        on('click', event => { if (event.target.closest('[data-dismiss]')) leave(); });
        on('submit', event => { submitted = !event.defaultPrevented; });
        window.addEventListener('beforeunload', event => { if (changed()) event.preventDefault(); }, { signal: listeners.signal });
        on('keydown', event => { if (event.key === 'Tab') cycleTab(dialog, event); });

        effect(() => readState(open => {
            shown = open;
            if (!open) {
                if (dialog.open) dialog.close();
            } else if (!dialog.open) {
                dialog.showModal();
                submitted = false;
                // The form is filled in by then. One that was rejected counts
                // as changed.
                opened = state();
                setTimeout(() => { opened = dialog.querySelector('#form-error')?.checkVisibility() ? null : state(); });
                if (dialog.querySelector('[autofocus]')) return;
                Alpine.nextTick(() => {
                    const fields = [...dialog.querySelectorAll(FIELDS)].filter(el => el.checkVisibility());
                    (fields.find(el => el.matches('[aria-invalid="true"]')) ?? fields[0])?.focus();
                });
            }
        }));
        cleanup(() => listeners.abort());
    }

    // The app-wide confirmation. Listens for a "confirm" event carrying a title,
    // a message, the buttons' labels, and either the url to POST to or the
    // onConfirm to run. Alpine calls any function an expression evaluates to,
    // so no directive may name the callback.
    function confirmDialog() {
        return {
            open: false,
            url: '',
            title: '',
            message: '',
            action: '',
            cancel: '',
            unsaved: false,
            callback: null,
            ask({ url = '', title, message = '', action, cancel = 'Cancel', onConfirm = null }) {
                this.url = url;
                this.title = title;
                this.message = message;
                this.action = action;
                this.cancel = cancel;
                this.callback = onConfirm;
                this.unsaved = url !== '' && document.querySelector('[data-dirty]') !== null;
                this.open = true;
            },
            proceed() {
                this.open = false;
                this.callback();
            },
        };
    }

    function toast() {
        const timeout = Number(this.$el.dataset.timeout);

        return {
            show: true,
            timer: 0,
            init() {
                if (timeout) this.timer = setTimeout(() => { this.show = false; }, timeout);
            },
            destroy() { clearTimeout(this.timer); },
        };
    }

    function refreshRegion() {
        return {
            refreshError: false,
            region: {
                ['@htmx:after-request'](event) { if (event.detail.successful) this.refreshError = false; },
                ['@htmx:response-error'](event) {
                    // What the page shows no longer exists: show that instead.
                    if (event.detail.xhr.status === 404) window.location.reload();
                    else this.refreshError = true;
                },
                ['@htmx:send-error']() { this.refreshError = true; },
            },
        };
    }

    function copyField() {
        return {
            message: '',
            async copy() {
                const field = this.$refs.value;
                try {
                    await navigator.clipboard.writeText(field.value);
                    this.message = 'Copied.';
                } catch {
                    field.focus();
                    field.select();
                    this.message = 'Selected. Use your device’s Copy command.';
                }
            },
        };
    }

    window.formState = formState;
    document.addEventListener('alpine:init', () => {
        Alpine.directive('dialog', dialogDirective);
        Alpine.data('confirmDialog', confirmDialog);
        Alpine.data('toast', toast);
        Alpine.data('refreshRegion', refreshRegion);
        Alpine.data('copyField', copyField);
    });
})();
