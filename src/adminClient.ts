export class AdminClient {
    private baseUrl: string;
    private token: string;

    constructor(port: number, token: string) {
        this.baseUrl = `http://127.0.0.1:${port}/api`;
        this.token = token;
    }

    private async request(endpoint: string, method: string = 'GET', body?: any): Promise<any> {
        const headers: Record<string, string> = {
            'Authorization': `Bearer ${this.token}`,
            'Content-Type': 'application/json'
        };

        const init: RequestInit = {
            method,
            headers
        };

        if (body) {
            init.body = JSON.stringify(body);
        }

        const response = await fetch(`${this.baseUrl}${endpoint}`, init);
        if (!response.ok) {
            throw new Error(`Admin API error: ${response.status} ${response.statusText}`);
        }

        return await response.json();
    }

    public async getStatus() {
        return this.request('/status');
    }

    public async getConfig() {
        return this.request('/config');
    }

    public async updateConfig(config: any) {
        return this.request('/config', 'PUT', config);
    }

    public async updateMappings(mappings: any) {
        return this.request('/mappings', 'PUT', mappings);
    }

    public async updateProviders(providers: any) {
        return this.request('/providers', 'PUT', providers);
    }

    public async getUsage(range: 'day' | 'month' = 'day') {
        return this.request(`/usage?range=${range}`);
    }

    public async getUsageSummary() {
        return this.request('/usage/summary');
    }

    public async restart() {
        return this.request('/restart', 'POST');
    }

    public async getTraceStatus() {
        return this.request('/trace');
    }

    public async setTrace(enabled: boolean) {
        return this.request('/trace', 'POST', { enabled });
    }
}
