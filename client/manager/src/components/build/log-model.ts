import { ISessionLog, SessionStatus } from '@polo/common/state/types';

const ansi = /\x1b\[[0-9;?]*[A-Za-z]/g;
export const clean = (text: string) => text.replace(ansi, '');

export type TTone = 'bad' | 'good' | 'warn' | '';

export interface ILogLine {
    uuid  : string;
    when  : number;
    text  : string;
    stream: 'stdout' | 'stderr';
}

/** A block of the log: a line of Polo, or a command with its output */
export type TBlock =
    | { kind: 'polo'; uuid: string; when: number; text: string; tone: TTone }
    | { kind: 'cmd'; uuid: string; when: number; cmd: string; lines: ILogLine[]; end: number | null };

const toneOf = (log: ISessionLog, text: string): TTone => {
    if (log.type === 'error' || log.type === 'critical' || /fail|error|abort|halting|exceeded/i.test(text)) return 'bad';
    if (/passed|available|^session started|healthy$/i.test(text)) return 'good';
    if (log.type === 'warn') return 'warn';
    return '';
};

/** blocksOf groups the output of each command under it; a line of Polo ends the command before it */
export function blocksOf(logs: ISessionLog[]): TBlock[] {
    const blocks: TBlock[] = [];
    let current: Extract<TBlock, { kind: 'cmd' }> | null = null;
    for (const log of logs) {
        const when = Date.parse(log.when);
        const text = clean(log.message);
        if (log.type === 'stdin') {
            if (current) current.end = when;
            current = { kind: 'cmd', uuid: log.uuid, when, cmd: text, lines: [], end: null };
            blocks.push(current);
        } else if (log.type === 'stdout' || log.type === 'stderr') {
            if (current) {
                current.lines.push({ uuid: log.uuid, when, text, stream: log.type });
            } else {
                blocks.push({ kind: 'polo', uuid: log.uuid, when, text, tone: '' });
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
}

export function progressOf(logs: ISessionLog[], metrics: { object: string; duration: number }[], status: SessionStatus | undefined, createdAt: number): IBuildProgress {
    let failures = 0, firstCommand: number | null = null, readyAt: number | null = null, firstHealth: number | null = null;
    for (const log of logs) {
        const when = Date.parse(log.when);
        if (log.type === 'stdin' && firstCommand == null) firstCommand = when;
        const m = log.message.match(healthFailure);
        if (m) {
            failures = Math.max(failures, Number(m[1]));
            firstHealth ??= when;
        }
        if (log.message === 'Session available' || log.message === 'Session started') readyAt = when;
    }
    // The metrics of the session object are in nanoseconds (those of .../metrics in milliseconds)
    const metric = (name: string) => {
        const ns = metrics.find(m => m.object === name)?.duration;
        return ns == null ? undefined : ns / 1e6;
    };
    const prepare = metric('Prepare folder'), commands = metric('Startup commands');
    const checkoutEnd = prepare != null ? createdAt + prepare : firstCommand;
    const commandsEnd = checkoutEnd != null && commands != null ? checkoutEnd + commands : null;
    const started = status === SessionStatus.STARTED || status === SessionStatus.DEGRADED;
    const phase = started || readyAt != null ? 3
        : commandsEnd != null || firstHealth != null ? 2
        : checkoutEnd != null ? 1 : 0;
    const lastAt = logs.length ? Date.parse(logs[logs.length - 1].when) : null;
    return { phase, failures, checkoutEnd, commandsEnd, readyAt, lastAt };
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
