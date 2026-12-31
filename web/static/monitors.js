// The monitor list's bulk actions and the monitor editor.
(function () {
    'use strict';

    const PASSIVE_TYPES = ['heartbeat', 'manual'];

    const SERVER_ONLY_TYPES = [...PASSIVE_TYPES, 'docker', 'command'];

    // Their settings say what to check. The server fills in the target.
    const TARGET_IN_SETTINGS = ['command', 'http_multi'];

    const TARGET_EXAMPLES = {
        http: 'https://example.com',
        tcp: 'host:port',
        dns: 'example.com',
        icmp: '8.8.8.8',
        tls: 'example.com:443',
        websocket: 'wss://example.com/ws',
        docker: 'container-name',
        domain: 'example.com',
        grpc: 'host:port',
        mqtt: 'broker:1883',
        smtp: 'mail.example.com',
        ssh: 'host:22',
        redis: 'host:6379',
        postgresql: 'host:5432',
        udp: 'host:port',
    };

    const OPERATORS = {
        eq: '=', neq: '!=', gt: '>', lt: '<', gte: '>=', lte: '<=',
        contains: 'contains', not_contains: 'not contains',
        matches: 'matches', not_matches: 'not matches',
        exists: 'exists',
    };

    const COMPARISONS = ['gt', 'lt', 'gte', 'lte'];
    const NUMERIC_TYPES = ['status_code', 'response_time', 'cert_expiry'];
    // Other types start with the first operator, which one saved without means.
    const START_OPERATORS = { response_time: 'lt', cert_expiry: 'gt' };

    function monitorList() {
        return {
            allowed: {},
            selected: [],
            bulkAction: '',
            bulkGroup: '',
            get selectable() { return [...new Set(Object.values(this.allowed).flat())]; },
            get allSelected() { return this.selectable.length > 0 && this.selectable.every(id => this.selected.includes(id)); },

            init() { this.syncPermissions(); },
            // Each refresh replaces the list, so drop rows that are gone or no longer allowed.
            syncPermissions() {
                const element = this.$root.querySelector('#monitor-list');
                if (!element) return;
                this.allowed = JSON.parse(element.dataset.bulkPermissions);
                this.selected = this.selected.filter(id => this.canSelect(id));
            },
            canSelect(id) { return this.selectable.includes(id); },
            can(action) { return this.selected.length > 0 && this.selected.every(id => this.allowed[action]?.includes(id)); },
            toggle(id) {
                if (!this.canSelect(id)) return;
                this.selected = this.selected.includes(id) ? this.selected.filter(other => other !== id) : [...this.selected, id];
            },
            toggleAll() { this.selected = this.allSelected ? [] : this.selectable; },
            submit(action) {
                this.bulkAction = action;
                this.$nextTick(() => this.$refs.bulkForm.submit());
            },
            confirmDelete() {
                const count = this.selected.length;
                this.$dispatch('confirm', {
                    title: count === 1 ? 'Delete 1 monitor?' : `Delete ${count} monitors?`,
                    message: 'Their check history and incidents go too. This cannot be undone.',
                    action: 'Delete',
                    onConfirm: () => this.submit('delete'),
                });
            },
        };
    }

    function monitorForm() {
        const config = JSON.parse(this.$el.dataset.config);

        return {
            ...editorSwitch(),
            monitorType: config.type,
            httpMethod: config.http_method,
            authMethod: config.auth_method,
            mtlsEnabled: config.mtls,
            httpHeaders: config.http_headers,
            wsHeaders: config.ws_headers,
            conditions: config.conditions,
            slaTarget: config.sla_target,
            dnsServer: config.dns_server,
            jsonDNSServer: config.dns_server,
            showAdvanced: config.show_advanced,
            advancedSettings: config.settings_as_json || config.type === 'http_multi',
            advancedAssertions: config.conditions_as_json,
            needsJSON: config.conditions_need_json,
            proxyInvalid: false,

            get passive() { return PASSIVE_TYPES.includes(this.monitorType); },
            get serverOnly() { return SERVER_ONLY_TYPES.includes(this.monitorType); },
            get targetInSettings() { return TARGET_IN_SETTINGS.includes(this.monitorType); },
            get hasSettings() { return !this.passive && this.monitorType !== 'icmp'; },
            get hasBody() { return config.has_body || ['POST', 'PUT', 'PATCH'].includes(this.httpMethod); },
            get targetLabel() { return this.monitorType === 'docker' ? 'Container name or ID' : 'Target'; },
            get targetExample() { return TARGET_EXAMPLES[this.monitorType] || ''; },

            init() {
                // Multi-step checks have no form; they are only editable as JSON.
                let asJSON = false;
                this.$watch('monitorType', (type, previous) => {
                    if (type === 'http_multi') {
                        asJSON = this.advancedSettings;
                        this.advancedSettings = true;
                    } else if (previous === 'http_multi') {
                        this.advancedSettings = asJSON;
                    }
                });
            },

            // A browser cannot point at an invalid field that is collapsed.
            revealInvalid(field) {
                if (this.showAdvanced) return;
                this.showAdvanced = true;
                this.$nextTick(() => field.reportValidity());
            },

            get proxyDNSServer() { return this.advancedSettings ? this.jsonDNSServer : this.dnsServer; },
            readJSONDNS(text) {
                try {
                    const server = JSON.parse(text)?.server;
                    this.jsonDNSServer = typeof server === 'string' ? server : '';
                } catch {
                    this.jsonDNSServer = '';
                }
            },
            proxySupports(option) {
                if (!option.dataset.monitorTypes.split(' ').includes(this.monitorType)) return false;
                return this.monitorType !== 'dns' || this.proxyDNSServer.trim() !== '';
            },
            checkProxy(select) {
                const option = select.selectedOptions[0];
                this.proxyInvalid = Boolean(option?.value) && !this.proxySupports(option);
                select.setCustomValidity(this.proxyInvalid ? 'Choose a compatible proxy or No proxy.' : '');
            },

            // A saved target stays inactive on a passive monitor until it is changed.
            get slaLocked() { return this.passive && config.keeps_inactive_sla && Number(this.slaTarget) === config.saved_sla; },
            checkSLA(input) {
                const conflict = this.passive && !this.slaLocked && Number(this.slaTarget) > 0;
                input.setCustomValidity(conflict ? 'Set the SLA target to 0 before changing to a manual or heartbeat monitor.' : '');
            },

            // A saved condition keeps its type, even one that this monitor type cannot fill.
            typesFor(current) {
                return config.condition_types.filter(type => type.value === current || !type.monitor_types || type.monitor_types.includes(this.monitorType));
            },
            newCondition() {
                const condition = { type: this.typesFor()[0].value, target: '', value: '', degraded: false };
                this.changeType(condition, condition.type);
                return condition;
            },
            addConditionGroup() { this.conditions.groups.push({ operator: 'and', conditions: [this.newCondition()] }); },
            operatorsFor(type) { return config.operators[type].map(operator => [operator, OPERATORS[operator]]); },
            changeType(condition, type) { condition.operator = START_OPERATORS[type] ?? config.operators[type][0]; },
            // Rows are reused, so an error would stay behind at another condition.
            remove(list, index) {
                list.splice(index, 1);
                const error = this.$root.querySelector('.condition-group #form-error');
                if (!error) return;
                Alpine.$data(error).unmark();
                error.remove();
            },
            needsTarget(type) { return type === 'json_path' || type === 'header'; },
            needsNumber({ type, operator }) { return NUMERIC_TYPES.includes(type) || COMPARISONS.includes(operator); },
            needsValue(operator) { return operator !== 'exists'; },
        };
    }

    function tagPicker() {
        const tags = JSON.parse(this.$el.dataset.tags);

        return {
            tags,
            get selected() { return this.tags.filter(tag => tag.selected); },
            toggle(index) {
                this.tags[index].selected = !this.tags[index].selected;
            },
        };
    }

    document.addEventListener('alpine:init', () => {
        Alpine.data('monitorList', monitorList);
        Alpine.data('monitorForm', monitorForm);
        Alpine.data('tagPicker', tagPicker);
    });
})();
