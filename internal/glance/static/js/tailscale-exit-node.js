const endpoint = `${pageData.baseURL}/api/tailscale/exit-node`;
const statusLabels = {
    off: 'Off',
    syncing: 'Waiting for Tailscale',
    'awaiting-approval': 'Awaiting approval',
    'approval-unknown': 'Approval unknown',
    available: 'Available',
};

class TailscaleExitNode extends HTMLElement {
    #timer;
    #busy = false;
    #advertised = null;
    #button;
    #status;
    #approvalLink;

    connectedCallback() {
        if (!this.#button) {
            // A shadow root keeps controls out of Glance's widget morphing.
            const root = this.attachShadow({ mode: 'open' });
            const style = document.createElement('link');
            style.rel = 'stylesheet';
            style.href = new URL('../css/tailscale-exit-node.css', import.meta.url);
            this.#button = document.createElement('button');
            this.#button.type = 'button';
            this.#button.className = 'exit-node-switch';
            this.#button.setAttribute('role', 'switch');
            this.#button.setAttribute('aria-checked', 'false');
            this.#button.textContent = 'Exit node';
            this.#button.title = 'Advertise this device as an exit node. Other devices choose whether to use it.';
            this.#button.disabled = true;
            this.#button.addEventListener('click', () => this.#update(!this.#advertised));
            this.#status = document.createElement('span');

            this.#status.setAttribute('role', 'status');
            this.#status.textContent = 'Checking…';
            this.#approvalLink = document.createElement('a');

            this.#approvalLink.href = 'https://login.tailscale.com/admin/machines';
            this.#approvalLink.target = '_blank';
            this.#approvalLink.rel = 'noopener noreferrer';
            this.#approvalLink.textContent = 'Approve in Tailscale';
            this.#approvalLink.hidden = true;
            const label = this.dataset.device;
            if (label) {
                this.#button.textContent = '';
                this.#button.setAttribute('aria-label', 'Exit node');
                const row = document.createElement('div');
                row.className = 'exit-node-row';
                const copy = document.createElement('div');
                copy.className = 'exit-node-copy';
                const title = document.createElement('strong');
                title.textContent = 'Exit node';
                const meta = document.createElement('div');
                meta.className = 'exit-node-meta';
                meta.append(`${label} · `, this.#status);
                copy.append(title, meta);
                row.append(copy, this.#button);
                root.append(style, row, this.#approvalLink);
            } else {
                root.append(style, this.#button, this.#status, this.#approvalLink);
            }
        }
        clearInterval(this.#timer);
        this.#timer = setInterval(() => {
            if (!document.hidden) this.#update();
        }, 10000);
        this.#update();
    }

    disconnectedCallback() {
        clearInterval(this.#timer);
    }

    async #update(enabled) {
        if (this.#busy) return;
        const writing = enabled !== undefined;
        this.#busy = true;
        // Keep the control focusable during network work.
        if (writing) {
            this.#button.setAttribute('aria-disabled', 'true');
            this.#status.classList.remove('exit-node-available');
            this.#status.textContent = 'Saving…';
        }
        try {
            const response = await fetch(endpoint, writing ? {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ enabled }),
            } : {});
            const result = await response.json();
            if (!response.ok || typeof result.advertised !== 'boolean' || !statusLabels[result.status]) {
                throw new Error(result.error || 'Exit node status unavailable');
            }
            this.#advertised = result.advertised;
            this.#button.setAttribute('aria-checked', String(result.advertised));
            this.#status.classList.toggle('exit-node-available', result.status === 'available');
            if (this.#status.textContent !== statusLabels[result.status]) this.#status.textContent = statusLabels[result.status];
            this.#approvalLink.hidden = result.status !== 'awaiting-approval';
        } catch (error) {
            this.#advertised = null;
            this.#status.classList.remove('exit-node-available');
            this.#status.textContent = error instanceof TypeError ? 'Exit node unavailable' : error.message;
            this.#approvalLink.hidden = true;
        } finally {
            this.#busy = false;
            this.#button.removeAttribute('aria-disabled');
            this.#button.disabled = this.#advertised === null;
        }
    }
}

customElements.define('tailscale-exit-node', TailscaleExitNode);
