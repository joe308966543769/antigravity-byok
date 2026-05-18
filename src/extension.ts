import * as vscode from 'vscode';
import { ProcessManager } from './processManager';
import { ConfigHijacker } from './configHijacker';
import { ProxyStatusBar } from './statusBar';
import { AdminClient } from './adminClient';
import { DashboardPanel } from './dashboard/DashboardPanel';
import * as crypto from 'crypto';

let processManager: ProcessManager;
let configHijacker: ConfigHijacker;
let statusBar: ProxyStatusBar;
let adminClient: AdminClient;
let adminToken: string;
let isProxyEnabled = false;
let updateTimer: NodeJS.Timeout;

export function activate(context: vscode.ExtensionContext) {
    console.log('Antigravity Proxy plugin is now active!');

    // Initialize modules
    processManager = new ProcessManager();
    configHijacker = new ConfigHijacker();
    statusBar = new ProxyStatusBar();

    // Read config
    const config = vscode.workspace.getConfiguration('antigravityProxy');
    const proxyPort = config.get<number>('enginePort') || 3000;
    const adminPort = config.get<number>('adminPort') || 3001;

    // Generate secure admin token
    adminToken = crypto.randomBytes(32).toString('hex');
    adminClient = new AdminClient(adminPort, adminToken);

    // Register commands
    context.subscriptions.push(
        vscode.commands.registerCommand('antigravityProxy.toggleMode', async () => {
            const options = ['Enable Proxy', 'Disable Proxy (Direct)', 'Show Dashboard', 'Show Logs'];
            const selection = await vscode.window.showQuickPick(options, {
                placeHolder: 'Select Vertex Proxy Action'
            });

            if (selection === 'Enable Proxy') {
                await startProxy(context.extensionPath, proxyPort, adminPort);
            } else if (selection === 'Disable Proxy (Direct)') {
                await stopProxy(context.extensionPath, proxyPort, adminPort);
            } else if (selection === 'Show Dashboard') {
                vscode.commands.executeCommand('antigravityProxy.openDashboard');
            } else if (selection === 'Show Logs') {
                vscode.commands.executeCommand('antigravityProxy.showLogs');
            }
        }),

        vscode.commands.registerCommand('antigravityProxy.openDashboard', () => {
            DashboardPanel.createOrShow(context.extensionPath, adminClient);
        }),

        vscode.commands.registerCommand('antigravityProxy.showLogs', () => {
            processManager.showLogs();
        }),

        vscode.commands.registerCommand('antigravityProxy.restartEngine', () => {
            processManager.restart(context.extensionPath, proxyPort, adminPort, adminToken);
        })
    );

    // Auto-start if enabled
    if (config.get<boolean>('enable') !== false) {
        startProxy(context.extensionPath, proxyPort, adminPort);
    } else {
        statusBar.updateState('direct');
    }

    // Periodic UI updates
    updateTimer = setInterval(updateStatus, 60000); // Every minute
}

async function startProxy(extensionPath: string, proxyPort: number, adminPort: number) {
    statusBar.updateState('connecting');
    processManager.start(extensionPath, proxyPort, adminPort, adminToken, 'proxy');

    // Wait a bit for engine to start
    setTimeout(async () => {
        try {
            await adminClient.getStatus();
            await configHijacker.enableProxy(proxyPort);
            isProxyEnabled = true;
            statusBar.updateState('proxy');
            updateStatus();
        } catch (e) {
            console.error('Failed to connect to proxy engine:', e);
            processManager.showLogs(); // Automatically show logs on error
            statusBar.updateState('error');
            vscode.window.showErrorMessage(`Failed to connect to proxy engine: ${e}`);
        }
    }, 15000);
}

async function stopProxy(extensionPath: string, proxyPort: number, adminPort: number) {
    statusBar.updateState('connecting');
    processManager.restart(extensionPath, proxyPort, adminPort, adminToken, 'direct');

    setTimeout(async () => {
        try {
            await adminClient.getStatus();
            await configHijacker.enableProxy(proxyPort);
            isProxyEnabled = false;
            statusBar.updateState('direct');
        } catch (e) {
            statusBar.updateState('error');
            vscode.window.showErrorMessage('Failed to connect to proxy engine.');
        }
    }, 2000);
}

async function updateStatus() {
    if (!isProxyEnabled) return;

    try {
        const summary = await adminClient.getUsageSummary();
        // summary is { today_prompt_tokens, today_candidate_tokens, today_total_tokens }
        const total = summary?.today_total_tokens ?? 0;
        const prompt = summary?.today_prompt_tokens ?? 0;
        const candidate = summary?.today_candidate_tokens ?? 0;

        if (total > 0) {
            const tooltip = `Prompt: ${prompt} tokens\nCandidate: ${candidate} tokens\nTotal: ${total} tokens`;
            statusBar.updateState('proxy', tooltip);
        } else {
            statusBar.updateState('proxy', 'No usage today');
        }
    } catch (e) {
        // Ignore errors if API is not available
    }
}

export function deactivate() {
    if (updateTimer) {
        clearInterval(updateTimer);
    }
    processManager.stop();
    statusBar.dispose();
}
