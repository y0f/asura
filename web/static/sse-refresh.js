// Server-sent events for the page that asks for them: an element with
// data-sse-url and data-sse-target refreshes its target on a relevant event.
// Only a visible page holds a connection: over HTTP/1.1 a browser opens six to
// a server, and six tabs would leave none for anything else.
(function () {
    'use strict';

    const EVENTS = [
        'incident.created', 'incident.acknowledged', 'incident.resolved', 'incident.reminder', 'incident.escalated',
        'content.changed', 'cert.changed', 'sla.breach',
    ];
    let source = null;
    let url = '';
    let missedEvents = false;

    function subscription() {
        return document.querySelector('[data-sse-url][data-sse-target]');
    }

    function refreshTarget() {
        // Refreshes replace the target element, so look it up for every event.
        const target = document.getElementById(subscription()?.dataset.sseTarget ?? '');
        if (target) htmx.trigger(target, 'sse:refresh');
    }

    function close() {
        source?.close();
        source = null;
        url = '';
    }

    // Follows boosted navigation. EventSource reconnects on its own after
    // transient errors, and the target's polling covers the gap.
    function sync() {
        const wanted = subscription()?.dataset.sseUrl;
        if (!wanted || document.hidden) {
            close();
            return;
        }
        if (source && url === wanted) return;
        close();
        url = wanted;
        source = new EventSource(url);
        for (const event of EVENTS) source.addEventListener(event, refreshTarget);
    }

    function suspend() {
        if (source) missedEvents = true;
        close();
    }

    function resume() {
        sync();
        if (!source || !missedEvents) return;
        missedEvents = false;
        refreshTarget();
    }

    document.addEventListener('htmx:afterSwap', sync);
    document.addEventListener('htmx:historyRestore', sync);
    document.addEventListener('visibilitychange', () => (document.hidden ? suspend() : resume()));
    window.addEventListener('pagehide', suspend);
    window.addEventListener('pageshow', resume);
})();
