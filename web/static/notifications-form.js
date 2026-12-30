// The notification channel editor.
(function () {
    'use strict';

    const DEFAULT_EVENTS = ['incident.created', 'incident.resolved', 'incident.reminder'];

    function blankForm() {
        return { name: '', type: 'webhook', enabled: true, min_severity: 'warning', settings_json: '{}' };
    }

    function blankSettings() {
        return {
            webhook: { url: '', secret: '' },
            telegram: { bot_token: '', chat_id: '' },
            discord: { webhook_url: '' },
            slack: { webhook_url: '', channel: '' },
            email: { host: '', port: 587, username: '', password: '', from: '', to: '', tls_mode: 'starttls', cc: '', bcc: '' },
            ntfy: { server_url: '', topic: '', priority: 3, tags: '', click_url: '' },
            teams: { webhook_url: '' },
            pagerduty: { routing_key: '' },
            opsgenie: { api_key: '', region: '' },
            pushover: { user_key: '', app_token: '', priority: 0, sound: '', device: '' },
            googlechat: { webhook_url: '' },
            matrix: { homeserver: '', access_token: '', room_id: '' },
            gotify: { server_url: '', app_token: '', priority: 5 },
        };
    }

    function notificationChannels() {
        const { action, draft, eventTypes } = this.$el.dataset;
        const knownEvents = JSON.parse(eventTypes);

        return {
            ...editorSwitch(),
            showForm: false,
            editId: 0,
            rejected: false,
            originalType: '',
            secretsSet: [],
            clearSecrets: [],
            advancedSettings: false,
            form: blankForm(),
            allEvents: false,
            selectedEvents: [...DEFAULT_EVENTS],
            ...blankSettings(),

            // A rejected submission comes back as data-draft and reopens the dialog.
            init() {
                if (!draft) return;
                this.open(JSON.parse(draft));
                this.rejected = true;
            },
            get formAction() { return this.editId ? `${action}/${this.editId}` : action; },
            get unknownEvents() { return this.selectedEvents.filter(event => !knownEvents.includes(event)); },
            get missingEvents() { return !this.allEvents && this.selectedEvents.length === 0; },
            shows(type) { return !this.advancedSettings && this.form.type === type; },
            // A secret may stay blank only while the channel keeps the type it
            // was saved with: stored secrets are not carried across types.
            kept(key) { return this.editId !== 0 && this.form.type === this.originalType && this.secretsSet.includes(key); },
            needs(type, key) { return this.shows(type) && !this.kept(key); },
            secretHint(key, example) { return this.kept(key) ? 'Saved. Leave blank to keep it.' : example; },

            reset() {
                this.editId = 0;
                this.rejected = false;
                this.originalType = '';
                this.secretsSet = [];
                this.clearSecrets = [];
                this.edited = {};
                this.advancedSettings = false;
                this.form = blankForm();
                this.allEvents = false;
                this.selectedEvents = [...DEFAULT_EVENTS];
                Object.assign(this, blankSettings());
            },
            create() {
                this.reset();
                this.showForm = true;
            },
            edit(control) {
                this.open(JSON.parse(control.dataset.record));
            },
            open(channel) {
                const settings = channel.settings || {};
                this.reset();
                this.editId = channel.id || 0;
                this.originalType = channel.type;
                this.secretsSet = channel.secrets_set || [];
                this.clearSecrets = channel.clear_secrets || [];
                this.form = {
                    name: channel.name, type: channel.type, enabled: channel.enabled,
                    min_severity: channel.min_severity || 'warning',
                    settings_json: channel.settings_json ?? JSON.stringify(settings),
                };
                this.advancedSettings = channel.settings_json !== undefined;
                this.allEvents = !channel.events?.length;
                this.selectedEvents = [...(channel.events || [])];
                const fields = this[channel.type];
                for (const key of Object.keys(fields)) {
                    const value = settings[key];
                    if (value === undefined || value === null || value === '') continue;
                    fields[key] = Array.isArray(value) ? value.join(', ') : value;
                }
                // ntfy sends without a priority as its default.
                this.ntfy.priority ||= 3;
                this.showForm = true;
            },
        };
    }

    document.addEventListener('alpine:init', () => Alpine.data('notificationChannels', notificationChannels));
})();
