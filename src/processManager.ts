import * as vscode from 'vscode';
import { spawn, ChildProcess } from 'child_process';
import * as path from 'path';

export class ProcessManager {
    private process: ChildProcess | null = null;
    private outputChannel: vscode.OutputChannel;
    private restartCount = 0;
    private maxRestarts = 5;
    private restartArgs: any = null;

    constructor() {
        this.outputChannel = vscode.window.createOutputChannel('Antigravity Proxy Engine');
    }

    public start(extensionPath: string, proxyPort: number, adminPort: number, adminToken: string, mode: string = 'proxy') {
        if (this.process) {
            // Wait for old process to cleanly exit before starting a new one
            this.restart(extensionPath, proxyPort, adminPort, adminToken, mode);
            return;
        }

        const enginePath = path.join(extensionPath, 'engine', 'engine');
        const configPath = path.join(extensionPath, 'engine', 'config.json');
        const dbPath = path.join(extensionPath, 'engine', 'proxy.db');

        this.outputChannel.appendLine(`Starting engine at ${enginePath}...`);
        
        const p = spawn(enginePath, [
            `--proxy-port=${proxyPort}`,
            `--admin-port=${adminPort}`,
            `--config-path=${configPath}`,
            `--db-path=${dbPath}`,
            `--mode=${mode}`
        ], {
            env: { ...process.env, ANTIGRAVITY_ADMIN_TOKEN: adminToken }
        });
        this.process = p;

        p.stdout?.on('data', (data) => {
            this.outputChannel.append(data.toString());
        });

        p.stderr?.on('data', (data) => {
            this.outputChannel.append(data.toString());
        });

        p.on('close', (code) => {
            this.outputChannel.appendLine(`Engine process exited with code ${code}`);
            
            // Only process the close event if it belongs to the current process
            if (this.process === p) {
                this.process = null;
                
                if (this.restartArgs) {
                    const args = this.restartArgs;
                    this.restartArgs = null;
                    this.restartCount = 0;
                    this.start(args.extensionPath, args.proxyPort, args.adminPort, args.adminToken, args.mode);
                } else if (code !== 0 && code !== null && this.restartCount < this.maxRestarts) {
                    this.restartCount++;
                    this.outputChannel.appendLine(`Restarting engine (attempt ${this.restartCount}/${this.maxRestarts})...`);
                    setTimeout(() => this.start(extensionPath, proxyPort, adminPort, adminToken, mode), 2000);
                }
            }
        });
    }

    public stop() {
        if (this.process) {
            this.outputChannel.appendLine('Stopping engine...');
            this.restartArgs = null;
            this.process.kill('SIGTERM');
            // We do not set this.process = null here so that the close listener can handle cleanup
        }
    }

    public restart(extensionPath: string, proxyPort: number, adminPort: number, adminToken: string, mode: string = 'proxy') {
        if (this.process) {
            this.restartArgs = { extensionPath, proxyPort, adminPort, adminToken, mode };
            this.process.kill('SIGTERM');
        } else {
            this.start(extensionPath, proxyPort, adminPort, adminToken, mode);
        }
    }

    public showLogs() {
        this.outputChannel.show();
    }
}
