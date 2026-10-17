import React, { useEffect, useRef } from 'react';
import { getLogsWSURL } from '@polo/common/api/session';
import { ITheme, Terminal } from '@xterm/xterm';
import { AttachAddon } from '@xterm/addon-attach';
import { FitAddon } from '@xterm/addon-fit';
import { SerializeAddon } from '@xterm/addon-serialize';
import { Unicode11Addon } from '@xterm/addon-unicode11';
import { WebLinksAddon } from '@xterm/addon-web-links';
import '@xterm/xterm/css/xterm.css';

// The colors of the build log (design system v2)
const theme: ITheme = {
    background: '#121114',
    foreground: '#dcd7dc',
    cursor: '#121114',
    selectionBackground: '#7e2a2f',
    selectionForeground: '#ffffff',
    red: '#e07a6c',
    brightRed: '#f2a39a',
    green: '#8fc79c',
    brightGreen: '#b2e0bc',
    yellow: '#cfa86e',
    brightYellow: '#d6bd92',
    blue: '#8fa3c9',
    brightBlue: '#a796c4',
    magenta: '#c79bb4',
    brightMagenta: '#c79bb4',
    cyan: '#7fb5bf',
    brightCyan: '#7fb5bf',
    black: '#36323a',
    brightBlack: '#756c75',
    white: '#dcd7dc',
    brightWhite: '#f2f0f2',
};

/** Terminal is the raw output of the session in xterm (with advanced_terminal_output), from its logs socket */
export const SessionTerminal = ({ uuid }: { uuid: string }) => {
    const container = useRef<HTMLDivElement>(null);
    useSessionTerminal(uuid, container);
    return <div ref={container} className="pb-terminal" />;
};

/** useSessionTerminal shows the output of the session in an xterm attached to its logs socket */
const useSessionTerminal = (uuid: string, container: React.RefObject<HTMLDivElement | null>) => {
    useEffect(() => {
        if (!container.current)
            return;

        const terminal = new Terminal({
            cursorBlink: false,
            disableStdin: true,
            cols: 128,
            allowProposedApi: true,
            allowTransparency: true,
            theme,
            fontFamily: "'IBM Plex Mono', ui-monospace, monospace",
            fontWeight: '400',
            fontSize: 13,
            lineHeight: 1.15,
        });
        terminal.open(container.current);

        const protocol = location.protocol === 'https:' ? 'wss://' : 'ws://';
        const ws = new WebSocket(`${protocol}${location.host}${getLogsWSURL(uuid)}`);

        const attachAddon = new AttachAddon(ws);
        const fitAddon = new FitAddon();
        terminal.loadAddon(fitAddon);
        terminal.loadAddon(new SerializeAddon());
        terminal.loadAddon(new WebLinksAddon());
        terminal.loadAddon(new Unicode11Addon());

        let fitTimeout: ReturnType<typeof setTimeout> | undefined;
        ws.onopen = function() {
            terminal.loadAddon(attachAddon);
            terminal.focus();
            fitTimeout = setTimeout(() => fitAddon.fit(), 0);
        };

        const resizeSubscription = terminal.onResize(function(event) {
            if (ws.readyState !== WebSocket.OPEN) return;
            const size = JSON.stringify({ cols: event.cols, rows: event.rows + 1 });
            ws.send(new TextEncoder().encode("\x01" + size));
        });

        const onWindowResize = () => fitAddon.fit();
        window.addEventListener('resize', onWindowResize);

        return () => {
            clearTimeout(fitTimeout);
            window.removeEventListener('resize', onWindowResize);
            resizeSubscription.dispose();
            ws.onopen = null;
            ws.close();
            terminal.dispose();
        }
    }, [uuid]);
}
