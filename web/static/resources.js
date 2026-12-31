// Create and edit dialogs for groups, tags, escalation policies, rotations,
// agents and maintenance windows, and the configuration import form.
(function () {
    'use strict';

    // Shared by every editor dialog: the form posts to data-action, or to
    // data-action/{id} while editing. blank() returns a fresh form model. A
    // rejected submission comes back as data-draft and reopens the dialog;
    // "rejected" is true while it is on screen.
    function editor(root, blank) {
        const { action, draft } = root.dataset;

        return {
            showForm: false,
            editId: 0,
            rejected: false,
            form: blank(),
            init() {
                if (!draft) return;
                this.open(JSON.parse(draft));
                this.rejected = true;
            },
            formAction() { return this.editId ? `${action}/${this.editId}` : action; },
            create() { this.open({}); },
            edit(control) {
                this.open(JSON.parse(control.dataset.record));
            },
            open(record) {
                const form = blank();
                for (const key of Object.keys(form)) form[key] = record[key] ?? form[key];
                this.editId = record.id || 0;
                this.rejected = false;
                this.form = form;
                this.showForm = true;
            },
        };
    }

    function groupEditor() {
        return editor(this.$el, () => ({ name: '', sort_order: 0 }));
    }

    function tagEditor() {
        return editor(this.$el, () => ({ name: '', color: '#005bbf' }));
    }

    function escalationEditor() {
        const step = () => ({ delay_minutes: 0, min_severity: 'warning', notification_channel_ids: [] });

        return {
            ...editor(this.$el, () => ({ name: '', description: '', enabled: true, repeat: false, steps: [step()] })),
            addStep() { this.form.steps.push(step()); },
            // Rows are reused, so an error would stay behind at another step.
            removeStep(index) {
                this.form.steps.splice(index, 1);
                this.rejected = false;
            },
            moveStep(index, offset) {
                const [moved] = this.form.steps.splice(index, 1);
                this.form.steps.splice(index + offset, 0, moved);
                this.rejected = false;
            },
            toggleChannel(index, id) {
                const current = this.form.steps[index];
                const ids = current.notification_channel_ids;
                current.notification_channel_ids = ids.includes(id) ? ids.filter(other => other !== id) : [...ids, id];
            },
        };
    }

    function agentEditor() {
        return editor(this.$el, () => ({ name: '', location: '' }));
    }

    function maintenanceEditor() {
        const dialog = editor(this.$el, () => ({ name: '', recurring: '', cron_expr: '', time_zone: '', start_time: '', end_time: '', lasts: 1, lasts_unit: 3600, monitor_ids: [], all_monitors: false, show_on_status_pages: false }));

        return {
            ...dialog,
            given: {},
            timeZones: Intl.supportedValuesOf?.('timeZone') ?? [],
            open(record) {
                this.given = record;
                // A window that repeats keeps its zone, even if it is empty.
                const repeats = record.recurring && record.recurring !== 'manual';
                dialog.open.call(this, { ...record, time_zone: repeats ? record.time_zone : shownTimeZone(), start_time: wallTime(record.start_time), end_time: wallTime(record.end_time) });
            },
        };
    }

    function rotationEditor() {
        const rotation = editor(this.$el, () => ({ name: '', period: 'daily', channel_ids: [] }));
        const { override } = this.$el.dataset;

        return {
            ...rotation,
            showOverride: false,
            overrideURL: '',
            overridden: false,
            overrideChannel: '',
            overrideUntil: '',
            givenUntil: '',
            init() {
                rotation.init.call(this);
                if (!override) return;
                this.openOverride(JSON.parse(override));
                this.rejected = true;
            },
            override(control) { this.openOverride(control.dataset); },
            openOverride({ url, overridden = false, channel = '', until = '' }) {
                this.overrideURL = url;
                this.overridden = Boolean(overridden);
                this.overrideChannel = channel;
                this.overrideUntil = wallTime(until);
                this.givenUntil = until;
                this.rejected = false;
                this.showOverride = true;
            },
            // The channel's place in the rotation, or 0.
            turn(element) { return this.form.channel_ids.indexOf(Number(element.dataset.id)) + 1; },
            toggleChannel(input) {
                const id = Number(input.dataset.id);
                const ids = this.form.channel_ids;
                this.form.channel_ids = ids.includes(id) ? ids.filter(other => other !== id) : [...ids, id];
            },
        };
    }

    function importForm() {
        return {
            mode: 'merge',
            confirmed: false,
            guard(event) {
                if (this.mode !== 'replace' || this.confirmed) return;
                event.preventDefault();
                const form = event.target;
                this.$dispatch('confirm', {
                    title: 'Replace the configuration?',
                    message: form.dataset.replaceMessage,
                    action: 'Replace',
                    onConfirm: () => {
                        this.confirmed = true;
                        form.requestSubmit();
                        this.confirmed = false;
                    },
                });
            },
        };
    }

    document.addEventListener('alpine:init', () => {
        Alpine.data('groupEditor', groupEditor);
        Alpine.data('tagEditor', tagEditor);
        Alpine.data('escalationEditor', escalationEditor);
        Alpine.data('agentEditor', agentEditor);
        Alpine.data('maintenanceEditor', maintenanceEditor);
        Alpine.data('rotationEditor', rotationEditor);
        Alpine.data('importForm', importForm);
    });
})();
