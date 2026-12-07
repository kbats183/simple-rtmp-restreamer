class RTMPRestreamer {
    constructor() {
        this.apiBase = 'api/streams';
        this.init();
    }

    init() {
        this.setupEventListeners();
        this.loadStreams();
        setInterval(() => this.loadStreams(), 5000); // Refresh every 5 seconds
    }

    setupEventListeners() {
        document.getElementById('addStreamBtn').addEventListener('click', () => this.showAddStreamModal());
        document.getElementById('refreshBtn').addEventListener('click', () => this.loadStreams());
        
        // Modal controls
        document.querySelectorAll('.close').forEach(closeBtn => {
            closeBtn.addEventListener('click', () => this.closeModals());
        });
        
        document.querySelectorAll('.cancel-btn').forEach(cancelBtn => {
            cancelBtn.addEventListener('click', () => this.closeModals());
        });

        // Click outside modal to close
        window.addEventListener('click', (e) => {
            if (e.target.classList.contains('modal')) {
                this.closeModals();
            }
        });

        document.getElementById('webhookForm').addEventListener('submit', e => this.saveWebhooks(e));

        // Form submissions
        document.getElementById('addStreamForm').addEventListener('submit', (e) => this.handleAddStream(e));
        document.getElementById('addTargetForm').addEventListener('submit', (e) => this.handleAddTarget(e));
    }

    async loadStreams() {
        try {
            const response = await fetch(`${this.apiBase}/-/status`);
            if (!response.ok) throw new Error(`HTTP ${response.status}`);
            
            const streams = await response.json();
            await this.renderStreams(streams || []);
        } catch (error) {
            console.error('Failed to load streams:', error);
            this.showError('Failed to load streams: ' + error.message);
        }
    }

    async renderStreams(streams) {
        const container = document.getElementById('streamsList');
        
        if (streams.length === 0) {
            container.innerHTML = '<div class="loading">No streams configured. Click "Add New Stream" to get started.</div>';
            return;
        }

        // Debug: log the streams data
        console.log('Streams data:', streams);

        // Sort streams alphabetically by name to maintain consistent order
        streams.sort((a, b) => a.name.localeCompare(b.name));
        
        const html = streams.map(stream => this.renderStreamCard(stream, stream.status)).join('');
        container.innerHTML = html;

        // Add event listeners for stream actions
        container.querySelectorAll('.delete-stream').forEach(btn => {
            btn.addEventListener('click', (e) => {
                const streamName = e.target.dataset.streamName;
                this.deleteStream(streamName);
            });
        });

        container.querySelectorAll('.edit-webhooks').forEach(btn => {
            btn.addEventListener('click', () => this.editWebhooks(btn.dataset.streamName));
        });

        container.querySelectorAll('.add-target').forEach(btn => {
            btn.addEventListener('click', (e) => {
                const streamName = e.target.dataset.streamName;
                this.showAddTargetModal(streamName);
            });
        });

        container.querySelectorAll('.delete-target').forEach(btn => {
            btn.addEventListener('click', (e) => {
                const streamName = e.target.dataset.streamName;
                const target = e.target.dataset.target;
                this.deleteTarget(streamName, target);
            });
        });
    }

    renderStreamCard(stream, status) {
        const isLive = status?.is_live || false;
        const bitrate = status?.bitrate || 0;
        const lastFrameTime = status?.last_frame_time ? new Date(status.last_frame_time * 1000).toLocaleString() : 'Never';
        
        const targetsHtml = stream.targets && stream.targets.length > 0 
            ? stream.targets.map(target => {
                // Handle both old format (string) and new format (object with name/url)
                const targetName = typeof target === 'string' ? target : (target?.name || '');
                const targetUrl = typeof target === 'string' ? target : (target?.url || '');
                return `
                    <div class="target-item">
                        <span class="target-name">${this.escapeHtml(targetName)}</span>
                        <span class="target-url">${this.escapeHtml(targetUrl)}</span>
                        <button class="btn btn-danger btn-tiny delete-target" data-stream-name="${this.escapeHtml(stream.name || '')}" data-target="${this.escapeHtml(targetUrl)}">×</button>
                    </div>
                `;
            }).join('')
            : '<div class="target-item">No targets configured</div>';

        return `
            <div class="stream-card ${isLive ? 'live' : 'offline'}">
                <div class="stream-header">
                    <div class="stream-name">${this.escapeHtml(stream.name || '')}</div>
                    <div class="stream-status ${isLive ? 'live' : 'offline'}">
                        <div class="status-dot"></div>
                        ${isLive ? 'LIVE' : 'OFFLINE'}
                    </div>
                </div>
                
                <div class="stream-info">
                    <div><strong>Bitrate:</strong> ${bitrate} kbps</div>
                    <div><strong>Last Frame:</strong> ${lastFrameTime}</div>
                    <div><strong>RTMP URL:</strong> rtmp://${location.hostname}/live/${this.escapeHtml(stream.name || '')}</div>
                </div>

                <div class="stream-targets">
                    <h4>Push Targets (${stream.targets ? stream.targets.length : 0}):</h4>
                    ${targetsHtml}
                </div>

                <div class="stream-actions">
                    <button class="btn btn-primary btn-small add-target" data-stream-name="${this.escapeHtml(stream.name || '')}">
                        Add Target
                    </button>
                    <button class="btn btn-secondary btn-small edit-webhooks" data-stream-name="${this.escapeHtml(stream.name || '')}">Quality webhooks</button>
                    <button class="btn btn-danger btn-small delete-stream" data-stream-name="${this.escapeHtml(stream.name || '')}">
                        Delete Stream
                    </button>
                </div>
            </div>
        `;
    }

    async editWebhooks(streamName) {
        const modal = document.getElementById('webhookModal');
        const field = document.getElementById('webhookUrls');
        const save = document.querySelector('#webhookForm button[type=submit]');
        this.currentStreamName = streamName;
        modal.style.display = 'block';
        field.value = '';
        field.disabled = save.disabled = true;
        try {
            const response = await fetch(`${this.apiBase}/${encodeURIComponent(streamName)}`, {cache: 'no-store'});
            if (!response.ok) throw new Error(`HTTP ${response.status}`);
            const stream = await response.json();
            if (streamName !== this.currentStreamName) return;
            field.value = (stream.webhooks || []).join('\n');
            field.disabled = save.disabled = false;
            field.focus();
        } catch (error) {
            if (streamName === this.currentStreamName) this.showError(error.message);
        }
    }

    readWebhooks(fieldId) {
        return document.getElementById(fieldId).value.split('\n').map(s => s.trim()).filter(Boolean);
    }

    async saveWebhooks(e) {
        e.preventDefault();
        const streamName = this.currentStreamName;
        const urls = this.readWebhooks('webhookUrls');
        try {
            const response = await fetch(`${this.apiBase}/${encodeURIComponent(streamName)}/webhooks`, {
                method: 'PUT',
                headers: {'Content-Type': 'application/json'},
                body: JSON.stringify(urls)
            });
            if (!response.ok) {
                const error = await response.json();
                throw new Error(error.error || `HTTP ${response.status}`);
            }
            if (streamName === this.currentStreamName) this.closeModals();
            this.showSuccess('Quality webhooks saved');
        } catch (error) {
            this.showError(error.message);
        }
    }

    showAddStreamModal() {
        document.getElementById('addStreamModal').style.display = 'block';
        document.getElementById('streamName').focus();
    }

    showAddTargetModal(streamName) {
        this.currentStreamName = streamName;
        document.getElementById('addTargetModal').style.display = 'block';
        document.getElementById('targetUrl').focus();
    }

    closeModals() {
        document.querySelectorAll('.modal').forEach(modal => {
            modal.style.display = 'none';
        });
        document.getElementById('webhookUrls').value = '';
        this.currentStreamName = null;
    }

    async handleAddStream(e) {
        e.preventDefault();
        
        const name = document.getElementById('streamName').value.trim();
        const targetsText = document.getElementById('streamTargets').value.trim();
        const webhooks = this.readWebhooks('streamWebhooks');
        
        if (!name) {
            this.showError('Stream name is required');
            return;
        }

        const targets = targetsText ? 
            targetsText.split('\n').map(t => t.trim()).filter(t => t).map(url => ({
                name: url,  // Use URL as name for backward compatibility
                url: url
            })) : 
            [];

        try {
            const response = await fetch(`${this.apiBase}`, {
                method: 'POST',
                headers: {
                    'Content-Type': 'application/json',
                },
                body: JSON.stringify({
                    name: name,
                    targets: targets,
                    webhooks: webhooks.length ? webhooks : undefined
                })
            });

            if (!response.ok) {
                const errorData = await response.json().catch(() => ({}));
                throw new Error(errorData.error || `HTTP ${response.status}`);
            }

            this.closeModals();
            document.getElementById('addStreamForm').reset();
            this.loadStreams();
            this.showSuccess('Stream created successfully');
        } catch (error) {
            console.error('Failed to create stream:', error);
            this.showError('Failed to create stream: ' + error.message);
        }
    }

    async handleAddTarget(e) {
        e.preventDefault();
        
        const targetName = document.getElementById('targetName').value.trim();
        const targetUrl = document.getElementById('targetUrl').value.trim();
        
        if (!targetName) {
            this.showError('Target name is required');
            return;
        }
        
        if (!targetUrl) {
            this.showError('Target URL is required');
            return;
        }

        if (!this.currentStreamName) {
            this.showError('No stream selected');
            return;
        }

        try {
            const response = await fetch(`${this.apiBase}/${encodeURIComponent(this.currentStreamName)}/targets`, {
                method: 'POST',
                headers: {
                    'Content-Type': 'application/json',
                },
                body: JSON.stringify({
                    name: targetName,
                    url: targetUrl,
                })
            });

            if (!response.ok) {
                const errorData = await response.json().catch(() => ({}));
                throw new Error(errorData.error || `HTTP ${response.status}`);
            }

            this.closeModals();
            document.getElementById('addTargetForm').reset();
            this.loadStreams();
            this.showSuccess('Target added successfully');
        } catch (error) {
            console.error('Failed to add target:', error);
            this.showError('Failed to add target: ' + error.message);
        }
    }

    async deleteStream(streamName) {
        if (!confirm(`Are you sure you want to delete stream "${streamName}"?`)) {
            return;
        }

        try {
            const response = await fetch(`${this.apiBase}/${encodeURIComponent(streamName)}`, {
                method: 'DELETE'
            });

            if (!response.ok) {
                const errorData = await response.json().catch(() => ({}));
                throw new Error(errorData.error || `HTTP ${response.status}`);
            }

            this.loadStreams();
            this.showSuccess('Stream deleted successfully');
        } catch (error) {
            console.error('Failed to delete stream:', error);
            this.showError('Failed to delete stream: ' + error.message);
        }
    }

    async deleteTarget(streamName, target) {
        if (!confirm(`Are you sure you want to delete target "${target}"?`)) {
            return;
        }

        try {
            const response = await fetch(`${this.apiBase}/${encodeURIComponent(streamName)}/targets`, {
                method: 'DELETE',
                headers: {
                    'Content-Type': 'application/json',
                },
                body: JSON.stringify({
                    target: target
                })
            });

            if (!response.ok) {
                const errorData = await response.json().catch(() => ({}));
                throw new Error(errorData.error || `HTTP ${response.status}`);
            }

            this.loadStreams();
            this.showSuccess('Target deleted successfully');
        } catch (error) {
            console.error('Failed to delete target:', error);
            this.showError('Failed to delete target: ' + error.message);
        }
    }

    showError(message) {
        this.showNotification(message, 'error');
    }

    showSuccess(message) {
        this.showNotification(message, 'success');
    }

    showNotification(message, type) {
        // Remove existing notifications
        document.querySelectorAll('.notification').forEach(n => n.remove());
        
        const notification = document.createElement('div');
        notification.className = `notification ${type}`;
        notification.style.cssText = `
            position: fixed;
            top: 20px;
            right: 20px;
            padding: 15px 20px;
            border-radius: 5px;
            color: white;
            font-weight: 500;
            z-index: 1001;
            max-width: 400px;
            word-wrap: break-word;
            ${type === 'error' ? 'background-color: #e74c3c;' : 'background-color: #27ae60;'}
        `;
        notification.textContent = message;
        
        document.body.appendChild(notification);
        
        setTimeout(() => {
            if (notification.parentNode) {
                notification.parentNode.removeChild(notification);
            }
        }, 5000);
    }

    escapeHtml(unsafe) {
        if (unsafe == null) return '';
        return String(unsafe)
            .replace(/&/g, "&amp;")
            .replace(/</g, "&lt;")
            .replace(/>/g, "&gt;")
            .replace(/"/g, "&quot;")
            .replace(/'/g, "&#039;");
    }
}

// Initialize the application
document.addEventListener('DOMContentLoaded', () => {
    new RTMPRestreamer();
});