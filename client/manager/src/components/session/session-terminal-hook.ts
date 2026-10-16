import { getLogsWSURL } from '@polo/common/api/session';
import { useEffect } from "react";
import { ITheme, Terminal } from '@xterm/xterm';
import { AttachAddon } from '@xterm/addon-attach';
import { FitAddon } from '@xterm/addon-fit';
import { SerializeAddon } from '@xterm/addon-serialize';
import { Unicode11Addon } from '@xterm/addon-unicode11';
import { WebLinksAddon } from '@xterm/addon-web-links';

const lightTheme: ITheme = {
    background: 'rgba(255, 255, 255, 0)',
    foreground: 'rgb(107, 114, 128)',
    selectionBackground: '#D8DEE9',
    selectionForeground: '#2E3440',
    brightBlue: '#5E81AC',
    brightCyan: '#D8DEE9',
    brightGreen: '#7B8B6F',
    brightMagenta: '#B48EAD',
    brightYellow: '#CDAE7A',
    brightRed: '#BF616A',
    brightBlack: 'rgba(46, 52, 64, .3)',
};

const darkTheme: ITheme = {
    background: 'rgba(255, 255, 255, 0)',
    foreground: 'rgb(229, 231, 235)',
    blue: '#81A1C1',
    black: '#D8DEE9',
    cyan: '#5E81AC',
    brightBlue: '#5E81AC',
    brightCyan: '#5E81AC',
    brightGreen: '#F4F8E8',
    brightMagenta: '#B48EAD',
    brightYellow: '#EBCB8B',
    brightRed: '#BF616A',
    selectionBackground: '#2E3440',
    selectionForeground: '#D8DEE9',
    brightBlack: 'rgba(229, 233, 240, .35)'
};

/** useSessionTerminal shows the output of the session in an xterm attached to its logs socket */
export const useSessionTerminal = (uuid: string, container: React.RefObject<HTMLDivElement | null>) => {
    useEffect(() => {
        if (!container.current)
            return;

        const darkMode = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches;

        const terminal = new Terminal({
            cursorBlink: false,
            disableStdin: true,
            cols: 128,
            allowProposedApi: true,
            allowTransparency: true,
            theme: darkMode ? darkTheme : lightTheme,
            fontFamily: 'Source Code Pro, monospace',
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
