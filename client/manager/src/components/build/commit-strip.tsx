import React from 'react';
import { IGraph, IGraphCommit, IGraphRef } from '@polo/common/state/types';
import { colors, laneOf, short } from '../home/model';

export type TPlace = {
    ref?   : IGraphRef;
    kind   : 'branch' | 'tag' | 'commit';
    lane   : string;
    caption: string;
};

/** placeOf finds where the commit of a session is: on its branch (or tag), how far from the head */
export function placeOf(graph: IGraph | undefined, checkout: string, hash: string): TPlace {
    if (!graph) return { kind: 'commit', lane: colors.main, caption: '' };
    const main = graph.main || 'main';
    const holds = (r: IGraphRef) => r.head === hash || r.commits.some(c => c.hash === hash);
    const ref = graph.refs.find(r => r.name === checkout && holds(r))
        ?? graph.refs.find(r => r.kind === 'branch' && r.main && holds(r))
        ?? graph.refs.find(r => r.kind === 'branch' && holds(r))
        ?? graph.refs.find(r => r.kind === 'tag' && r.head === hash);
    if (!ref) return { kind: 'commit', lane: colors.main, caption: 'A commit no branch or tag points to' };
    if (ref.kind === 'tag') return { ref, kind: 'tag', lane: colors.tag, caption: `Tag ${ref.name}${ref.merged ? ` on ${main}` : ''}` };
    const index = ref.commits.findIndex(c => c.hash === hash);
    const behind = index < 0 ? 0 : ref.commits.length - 1 - index;
    const n = ref.commits.length;
    const caption = behind > 0
        ? `${behind} commit${behind === 1 ? '' : 's'} behind the latest on ${ref.name}`
        : ref.main ? `Latest on ${ref.name}`
        : ref.merged ? `Latest on ${ref.name} · merged into ${main}`
        : `Latest on ${ref.name} · ${n}${ref.more ? '+' : ''} commit${n === 1 ? '' : 's'} on top of ${main}`;
    return { ref, kind: 'branch', lane: laneOf(graph, ref.name), caption };
}

type TDot = { key: string; x: number; y: number; size: number; fill: string; border: string; label: string; labelY: number; labelColor: string; ring: boolean };

/** CommitStrip draws the commit in its history: main, where the branch left it, the commits after */
export const CommitStrip = ({ graph, place, hash, ring }: {
    graph: IGraph | undefined;
    place: TPlace;
    hash : string;
    ring : { color: string; style: 'solid' | 'dashed'; spin: boolean };
}) => {
    const dots: TDot[] = [];
    const ref = place.ref;
    const mainRef = graph?.refs.find(r => r.main);
    const lane = place.lane;
    let branchShape = false;

    // A window of the commits of a ref that holds the commit and ends on the head
    const around = (commits: IGraphCommit[], size: number) => {
        const at = commits.findIndex(c => c.hash === hash);
        if (at < 0 || at >= commits.length - size) return commits.slice(-size);
        return [commits[at], ...commits.slice(-(size - 1))];
    };
    const put = (commits: IGraphCommit[], from: number, to: number, y: number, labelBelow: number, color: string) => {
        commits.forEach((c, i) => {
            const x = commits.length === 1 ? to : from + (to - from) * i / (commits.length - 1);
            const head = ref && c.hash === ref.head;
            const mine = c.hash === hash;
            dots.push({
                key: c.hash, x, y, size: head ? 13 : 10, fill: head ? '#f2f0f2' : color, border: color,
                label: mine || head || commits.length <= 3 ? short(c.hash) : '', labelY: labelBelow,
                labelColor: mine ? '#dcd7dc' : '#756c75', ring: mine,
            });
        });
    };

    if (ref?.kind === 'branch' && !ref.main && ref.fork) {
        branchShape = true;
        const before = mainRef?.commits.filter(c => c.hash !== ref.fork).slice(-1)[0];
        if (before) dots.push({ key: 'm0', x: 10, y: 12, size: 8, fill: '#9a929c', border: '#9a929c', label: '', labelY: 0, labelColor: '#756c75', ring: false });
        dots.push({ key: 'fork', x: 30, y: 12, size: 9, fill: '#9a929c', border: '#9a929c', label: `${graph?.main || 'main'} · ${short(ref.fork)}`, labelY: -12, labelColor: '#756c75', ring: false });
        const shown = around(ref.commits, 3);
        put(shown, shown.length === 1 ? 88 : Math.max(45, 88 - (shown.length - 1) * 26), 88, 33, 46, lane);
    } else if (ref?.kind === 'branch') {
        put(around(ref.commits, 4), 15, 88, 22, 36, ref.main ? '#9a929c' : lane);
    } else {
        dots.push({ key: hash, x: 50, y: 22, size: 13, fill: '#f2f0f2', border: lane, label: short(hash), labelY: 36, labelColor: '#dcd7dc', ring: true });
    }

    return <div className="pb-strip" aria-hidden="true">
        {branchShape ? <>
            <span className="line" style={{ top: 12, left: 0, right: 0 }} />
            <span className="lead" style={{ top: 12 }} />
            <span className="elbow" style={{ borderColor: lane }} />
            <span className="branch" style={{ borderColor: lane }} />
        </> : <>
            <span className="line" style={{ top: 22, left: 0, right: 0 }} />
            <span className="lead" style={{ top: 22 }} />
        </>}
        {dots.map(d => <React.Fragment key={d.key}>
            <span className="dot" style={{ left: d.x + '%', top: d.y, width: d.size, height: d.size, background: d.fill, borderColor: d.border }} />
            {d.ring && <span className={`ring ${ring.spin ? '--spin' : ''}`} style={{ left: d.x + '%', top: d.y, borderColor: ring.color, borderStyle: ring.style }} />}
            {d.label && <span className="label" style={{ left: d.x + '%', top: d.labelY, color: d.labelColor }}>{d.label}</span>}
        </React.Fragment>)}
    </div>;
};
