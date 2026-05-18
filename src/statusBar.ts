import * as vscode from 'vscode';

export class ProxyStatusBar {
    private statusBarItem: vscode.StatusBarItem;

    constructor() {
        this.statusBarItem = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Right, 100);
        this.statusBarItem.command = 'antigravityProxy.toggleMode';
        this.updateState('connecting');
        this.statusBarItem.show();
    }

    public updateState(state: 'direct' | 'proxy' | 'debug' | 'error' | 'connecting', usageStats?: string) {
        switch (state) {
            case 'proxy':
                this.statusBarItem.text = '$(shield) Vertex Proxy: Active';
                this.statusBarItem.backgroundColor = undefined;
                break;
            case 'direct':
                this.statusBarItem.text = '$(globe) Vertex Proxy: Direct';
                this.statusBarItem.backgroundColor = undefined;
                break;
            case 'debug':
                this.statusBarItem.text = '$(bug) Vertex Proxy: Debug';
                this.statusBarItem.backgroundColor = new vscode.ThemeColor('statusBarItem.warningBackground');
                break;
            case 'error':
                this.statusBarItem.text = '$(error) Vertex Proxy: Error';
                this.statusBarItem.backgroundColor = new vscode.ThemeColor('statusBarItem.errorBackground');
                break;
            case 'connecting':
                this.statusBarItem.text = '$(sync~spin) Vertex Proxy: Starting';
                this.statusBarItem.backgroundColor = undefined;
                break;
        }

        if (usageStats) {
            this.statusBarItem.tooltip = `Today's Usage:\n${usageStats}`;
        } else {
            this.statusBarItem.tooltip = 'Click to toggle mode';
        }
    }

    public dispose() {
        this.statusBarItem.dispose();
    }
}
