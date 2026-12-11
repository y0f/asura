// A public status page's hover details and subscription form.
(function () {
    'use strict';

    function uptimeHistory() {
        return {
            label: '',
            left: 0,
            top: 0,
            inspect(event) {
                this.label = event.target.dataset.label || '';
                if (!this.label) return;
                const bar = event.target.getBoundingClientRect();
                this.$nextTick(() => {
                    const width = this.$refs.tooltip.offsetWidth;
                    this.left = Math.max(8, Math.min(bar.left + bar.width / 2 - width / 2, document.documentElement.clientWidth - width - 8));
                    this.top = bar.top - 40;
                });
            },
        };
    }

    function subscription() {
        const { type, rejected } = this.$el.dataset;

        return {
            open: false,
            type,
            init() { if (rejected !== undefined || location.hash === '#subscribe-title') this.show(); },
            show() {
                this.open = true;
                this.$nextTick(() => this.$refs[this.type].focus());
            },
        };
    }

    document.addEventListener('alpine:init', () => {
        Alpine.data('uptimeHistory', uptimeHistory);
        Alpine.data('subscription', subscription);
    });
})();
