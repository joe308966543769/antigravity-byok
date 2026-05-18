import * as vscode from 'vscode';
import * as fs from 'fs';
import * as path from 'path';
import * as os from 'os';

export class ConfigHijacker {
    private getSettingsPath(): string {
        const platform = os.platform();
        let basePath = '';

        if (platform === 'win32') {
            basePath = process.env.APPDATA || path.join(os.homedir(), 'AppData', 'Roaming');
        } else if (platform === 'darwin') {
            basePath = path.join(os.homedir(), 'Library', 'Application Support');
        } else {
            basePath = path.join(os.homedir(), '.config');
        }

        return path.join(basePath, 'Antigravity', 'User', 'settings.json');
    }

    public async enableProxy(proxyPort: number) {
        const settingsPath = this.getSettingsPath();
        if (!fs.existsSync(settingsPath)) {
            vscode.window.showWarningMessage(`Settings file not found at ${settingsPath}`);
            return;
        }

        try {
            const content = fs.readFileSync(settingsPath, 'utf8');
            let settings = JSON.parse(content);
            settings['jetski.cloudCodeUrl'] = `http://127.0.0.1:${proxyPort}`;
            fs.writeFileSync(settingsPath, JSON.stringify(settings, null, 4));
            
            const action = await vscode.window.showInformationMessage('Antigravity Proxy enabled. Please reload window to apply changes.', 'Reload Window');
            if (action === 'Reload Window') {
                vscode.commands.executeCommand('workbench.action.reloadWindow');
            }
        } catch (error) {
            vscode.window.showErrorMessage(`Failed to update settings: ${error}`);
        }
    }

    public async disableProxy() {
        const settingsPath = this.getSettingsPath();
        if (!fs.existsSync(settingsPath)) {
            return;
        }

        try {
            const content = fs.readFileSync(settingsPath, 'utf8');
            let settings = JSON.parse(content);
            if ('jetski.cloudCodeUrl' in settings) {
                delete settings['jetski.cloudCodeUrl'];
                fs.writeFileSync(settingsPath, JSON.stringify(settings, null, 4));
                
                const action = await vscode.window.showInformationMessage('Antigravity Proxy disabled. Please reload window to apply changes.', 'Reload Window');
                if (action === 'Reload Window') {
                    vscode.commands.executeCommand('workbench.action.reloadWindow');
                }
            }
        } catch (error) {
            vscode.window.showErrorMessage(`Failed to revert settings: ${error}`);
        }
    }
}
