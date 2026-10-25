import { ISessionLog, SessionStatus } from '@polo/common/state/types';
import { ISpan, spansOf } from './ansi';

export type TTone = 'bad' | 'good' | 'warn' | '';

export interface ILogLine {
    uuid  : string;
    when  : number;
    /** Without its escape sequences: what is searched */
    text  : string;
    /** Its colours (the escape sequences of the output), null when it has none */
    spans : ISpan[] | null;
    stream: 'stdout' | 'stderr';
}

/** A block of the log: a line of Polo, a command with its output, or output after a line of Polo (a background command's) */
export type TBlock =
    | { kind: 'polo'; uuid: string; when: number; text: string; tone: TTone }
    | { kind: 'out'; uuid: string; when: number; line: ILogLine }
    | { kind: 'cmd'; uuid: string; when: number; cmd: string; lines: ILogLine[]; end: number | null; cut?: boolean };

const toneOf = (log: ISessionLog, text: string): TTone => {
    if (log.type === 'error' || log.type === 'critical' || /fail|error|abort|halting|exceeded/i.test(text)) return 'bad';
    if (/passed|available|^session started|healthy$/i.test(text)) return 'good';
    if (log.type === 'warn') return 'warn';
    return '';
};

// Each log is read once: the poller keeps its objects, and blocksOf runs again on every new line
const read = new WeakMap<ISessionLog, ILogLine>();
const lineOf = (log: ISessionLog) => {
    let line = read.get(log);
    if (!line) {
        const spans = spansOf(log.message);
        const text = spans ? spans.map(s => s.text).join('') : log.message;
        line = { uuid: log.uuid, when: Date.parse(log.when), text, spans, stream: log.type === 'stderr' ? 'stderr' : 'stdout' };
        read.set(log, line);
    }
    return line;
};

/** blocksOf groups the output of each command under it; a line of Polo ends the command before it */
export function blocksOf(logs: ISessionLog[]): TBlock[] {
    const blocks: TBlock[] = [];
    let current: Extract<TBlock, { kind: 'cmd' }> | null = null;
    for (const log of logs) {
        const line = lineOf(log);
        const { when, text } = line;
        if (log.type === 'stdin') {
            if (current) current.end = when;
            current = { kind: 'cmd', uuid: log.uuid, when, cmd: text, lines: [], end: null };
            blocks.push(current);
        } else if (log.type === 'stdout' || log.type === 'stderr') {
            if (!current && !blocks.length) {
                // Polo keeps the last lines of a session: the command this output comes from is gone
                current = { kind: 'cmd', uuid: `cut:${log.uuid}`, when, cmd: '', lines: [], end: null, cut: true };
                blocks.push(current);
            }
            if (current) {
                current.lines.push(line);
            } else {
                blocks.push({ kind: 'out', uuid: log.uuid, when, line });
            }
        } else {
            if (current) current.end = when;
            current = null;
            blocks.push({ kind: 'polo', uuid: log.uuid, when, text, tone: toneOf(log, text) });
        }
    }
    return blocks;
}

export const healthFailure = /^\[(\d+)\/(\d+)\] Session healthcheck failed/;

/** What the build went through, from its log, its metrics and its status */
export interface IBuildProgress {
    /** 0 checkout, 1 commands, 2 health check, 3 ready */
    phase       : 0 | 1 | 2 | 3;
    /** Failed health check attempts */
    failures    : number;
    /** When each phase ended (ms), as far as it is known */
    checkoutEnd : number | null;
    commandsEnd : number | null;
    readyAt     : number | null;
    lastAt      : number | null;
    /** When the current attempt began: a retried session starts over, in the same session */
    startedAt   : number;
}

export function progressOf(logs: ISessionLog[], metrics: { object: string; duration: number }[], status: SessionStatus | undefined, createdAt: number): IBuildProgress {
    // A retried session (startup.retries) builds again in the same session, its log going on:
    // only the current attempt counts, from its last "Creating session" line (the log may hold
    // fewer attempts than there were: it restarts with Polo). Polo starts the metrics over too
    let attempt = -1, from = 0;
    logs.forEach((log, i) => {
        if (log.message.startsWith('Creating session ')) {
            attempt++;
            from = i;
        }
    });
    const current = logs.slice(from);
    const startedAt = attempt >= 0 ? lineOf(logs[from]).when : createdAt;
    let failures = 0, firstCommand: number | null = null, readyAt: number | null = null, firstHealth: number | null = null;
    for (const log of current) {
        if (log.type === 'stdin' && firstCommand == null) firstCommand = lineOf(log).when;
        const m = log.message.match(healthFailure);
        if (m) {
            failures = Math.max(failures, Number(m[1]));
            firstHealth ??= lineOf(log).when;
        }
        if (log.message === 'Session available' || log.message === 'Session started') readyAt = lineOf(log).when;
    }
    // The metrics of the session object are in nanoseconds (those of .../metrics in milliseconds)
    const metric = (name: string) => {
        const ns = metrics.find(m => m.object === name)?.duration;
        return ns == null ? undefined : ns / 1e6;
    };
    const prepare = metric('Prepare folder'), commands = metric('Startup commands');
    const checkoutEnd = prepare != null ? startedAt + prepare : firstCommand;
    const commandsEnd = checkoutEnd != null && commands != null ? checkoutEnd + commands : null;
    const started = status === SessionStatus.STARTED || status === SessionStatus.DEGRADED;
    const phase = started || readyAt != null ? 3
        : commandsEnd != null || firstHealth != null ? 2
        : checkoutEnd != null ? 1 : 0;
    const lastAt = logs.length ? lineOf(logs[logs.length - 1]).when : null;
    return { phase, failures, checkoutEnd, commandsEnd, readyAt, lastAt, startedAt };
}

export const clock = (ms: number) => {
    const s = Math.max(0, Math.floor(ms / 1000));
    return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
};
export const seconds = (ms: number) => `${(Math.max(0, ms) / 1000).toFixed(1)}s`;
export const timeOfDay = (ms: number) => {
    const d = new Date(ms), p = (n: number) => String(n).padStart(2, '0');
    return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
};
