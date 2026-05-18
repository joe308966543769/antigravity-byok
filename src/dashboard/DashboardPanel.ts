import * as vscode from 'vscode';
import * as path from 'path';
import * as fs from 'fs';
import { AdminClient } from '../adminClient';

export class DashboardPanel {
    public static currentPanel: DashboardPanel | undefined;
    private readonly _panel: vscode.WebviewPanel;
    private readonly _extensionPath: string;
    private _disposables: vscode.Disposable[] = [];
    private _adminClient: AdminClient;

    public static createOrShow(extensionPath: string, adminClient: AdminClient) {
        const column = vscode.window.activeTextEditor
            ? vscode.window.activeTextEditor.viewColumn
            : undefined;

        if (DashboardPanel.currentPanel) {
            DashboardPanel.currentPanel._panel.reveal(column);
            return;
        }

        const panel = vscode.window.createWebviewPanel(
            'antigravityProxyDashboard',
            'Antigravity Proxy Dashboard',
            column || vscode.ViewColumn.One,
            {
                enableScripts: true,
                localResourceRoots: [vscode.Uri.file(path.join(extensionPath, 'src', 'dashboard'))]
            }
        );

        DashboardPanel.currentPanel = new DashboardPanel(panel, extensionPath, adminClient);
    }

    private constructor(panel: vscode.WebviewPanel, extensionPath: string, adminClient: AdminClient) {
        this._panel = panel;
        this._extensionPath = extensionPath;
        this._adminClient = adminClient;

        this._update();

        this._panel.onDidDispose(() => this.dispose(), null, this._disposables);

        this._panel.webview.onDidReceiveMessage(
            async message => {
                switch (message.command) {
                    case 'refresh':
                        await this.refreshData();
                        return;
                    case 'updateConfig':
                        try {
                            await this._adminClient.updateConfig(message.data);
                            vscode.window.showInformationMessage('Configuration updated successfully');
                            await this.refreshData();
                        } catch (e: any) {
                            vscode.window.showErrorMessage(`Failed to update config: ${e.message}`);
                        }
                        return;
                    case 'restart':
                        try {
                            await this._adminClient.restart();
                            vscode.window.showInformationMessage('Engine restart requested');
                        } catch (e: any) {
                            vscode.window.showErrorMessage(`Failed to restart: ${e.message}`);
                        }
                        return;
                    case 'setTrace':
                        try {
                            const result = await this._adminClient.setTrace(message.enabled);
                            // Immediately push the new state back to the webview.
                            this._panel.webview.postMessage({
                                command: 'traceUpdated',
                                enabled: result?.enabled ?? message.enabled
                            });
                        } catch (e: any) {
                            vscode.window.showErrorMessage(`Failed to toggle tracing: ${e.message}`);
                        }
                        return;
                }
            },
            null,
            this._disposables
        );
    }

    private async refreshData() {
        try {
            const status = await this._adminClient.getStatus();
            const config = await this._adminClient.getConfig();
            const usage = await this._adminClient.getUsage('day');
            const traceStatus = await this._adminClient.getTraceStatus();
            
            this._panel.webview.postMessage({
                command: 'updateData',
                data: { status, config, usage, traceEnabled: traceStatus?.enabled ?? false }
            });
        } catch (e) {
            console.error('Failed to fetch data for dashboard', e);
        }
    }

    public dispose() {
        DashboardPanel.currentPanel = undefined;
        this._panel.dispose();

        while (this._disposables.length) {
            const x = this._disposables.pop();
            if (x) {
                x.dispose();
            }
        }
    }

    private _update() {
        const webview = this._panel.webview;
        this._panel.title = 'Antigravity Proxy Dashboard';
        this._panel.webview.html = this._getHtmlForWebview(webview);
        
        // Initial data fetch
        setTimeout(() => this.refreshData(), 500);
    }

    private _getHtmlForWebview(webview: vscode.Webview) {
        const htmlPath = path.join(this._extensionPath, 'src', 'dashboard', 'webview.html');
        let html = fs.readFileSync(htmlPath, 'utf8');
        return html;
    }
}
