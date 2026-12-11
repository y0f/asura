// The custom theme editor on the appearance page.
(function () {
    'use strict';

    function themeEditor() {
        return {
            code: preferences.get('colors'),
            error: '',
            color(index) { return this.$store.preferences.colors.split(',')[index]; },
            setColor(index, value) {
                const colors = this.$store.preferences.colors.split(',');
                colors[index] = value;
                this.$store.preferences.colors = colors.join(',');
            },
            // Accepts a typed or pasted theme code.
            applyCode() {
                const applied = preferences.set('colors', this.code.replace(/\s/g, '').toLowerCase());
                this.error = applied ? '' : 'Enter four colours like #181818,#242424,#005fcc,#101010.';
            },
            init() {
                this.$watch('$store.preferences.colors', colors => {
                    this.code = colors;
                    this.error = '';
                });
            },
        };
    }

    document.addEventListener('alpine:init', () => Alpine.data('themeEditor', themeEditor));
})();
