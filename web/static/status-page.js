// A public status page's subscription form.
(function () {
    'use strict';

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

    document.addEventListener('alpine:init', () => Alpine.data('subscription', subscription));
})();
