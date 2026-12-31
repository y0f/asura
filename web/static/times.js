// Shows every <time data-format> in the visitor's time zone or in UTC. The
// server renders UTC text, which stays readable without this script.
(function () {
    'use strict';

    const CLOCK = { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' };
    const DAY = { month: 'short', day: 'numeric' };
    const FORMATS = {
        date: { ...DAY, year: 'numeric' },
        day: DAY,
        weekday: { weekday: 'long' },
        monthday: { day: 'numeric' },
        clock: CLOCK,
        time: CLOCK,
        minute: { ...DAY, ...CLOCK },
        second: { ...DAY, ...CLOCK, second: '2-digit' },
        full: { ...DAY, year: 'numeric', ...CLOCK, second: '2-digit' },
    };

    function formatTime(date, name) {
        const utc = inUTC();
        const options = { ...FORMATS[name] };
        if (utc) options.timeZone = 'UTC';
        if (utc && options.hour && name !== 'clock') options.timeZoneName = 'short';
        return new Intl.DateTimeFormat(undefined, options).format(date);
    }

    function inUTC() { return preferences.get('times') === 'utc'; }

    function shownTimeZone() {
        return inUTC() ? 'UTC' : new Intl.DateTimeFormat().resolvedOptions().timeZone;
    }

    function inputValue(date) { return date.toISOString().slice(0, 19).replace(/:00$/, ''); }

    // A form shows the time of day where the visitor is and posts it in UTC.
    // Both are the value of a datetime-local input.
    function wallTime(value) {
        if (!value || inUTC()) return value;
        const date = new Date(value + 'Z');
        return inputValue(new Date(date - date.getTimezoneOffset() * 60000));
    }

    // When the clock goes back, one hour happens twice, and new Date takes the
    // first. given is the UTC time the field was filled with: if that was in the
    // second, so is the time that replaces it.
    function utcTime(value, given) {
        if (!value || inUTC()) return value;
        const first = new Date(value);
        const shift = given ? new Date(given + 'Z') - new Date(wallTime(given)) : 0;
        const second = inputValue(new Date(+first + shift));
        return +new Date(wallTime(second)) === +first ? second : inputValue(first);
    }

    function postInUTC(event) {
        for (const input of event.target.querySelectorAll('[data-wall-time]')) {
            if (event.formData.has(input.name)) event.formData.set(input.name, utcTime(input.value, input.dataset.utc));
        }
    }

    function formatTimes() {
        const zone = shownTimeZone();
        for (const element of document.querySelectorAll('[data-time-zone]')) element.textContent = zone;

        for (const element of document.querySelectorAll('time[data-format]')) {
            const date = new Date(element.dateTime);
            if (element.dataset.format === 'relative') element.title = formatTime(date, 'full');
            else element.textContent = formatTime(date, element.dataset.format);
        }
    }

    window.formatTime = formatTime;
    window.wallTime = wallTime;
    window.shownTimeZone = shownTimeZone;
    document.addEventListener('formdata', postInUTC);
    document.addEventListener('DOMContentLoaded', formatTimes);
    document.addEventListener('htmx:afterSwap', formatTimes);
    window.addEventListener('preferences-changed', formatTimes);
})();
