import React, { useMemo, useState } from 'react';
import { IGraph, IGraphCommit } from '@polo/common/state/types';
import { IconGitBranch, IconGitCommit, IconHistory, IconMoodEmpty, IconTag, TIcon } from './icons';
import { colors, firstLine, hoursAgo, IBoardSession, rel, short } from './model';

type TProps = {
    inputRef: React.RefObject<HTMLInputElement | null>;
    query   : string;
    onQuery : (query: string) => void;
    graph   : IGraph | undefined;
    sessions: IBoardSession[];
    onOpen  : (ref: string | null, hash: string, commit?: IGraphCommit) => void;
    onLookUp: (id: string) => void;
};

type TResult = { icon: TIcon; label: string; sub: string; right: string; color: string; open: () => void };

/** SearchBox finds branches, tags and commits; any other hash is looked up in the history */
export const SearchBox = ({ inputRef, query, onQuery, graph, sessions, onOpen, onLookUp }: TProps) => {
    const [highlighted, setHighlighted] = useState(0);
    const q = query.trim().toLowerCase();

    const results = useMemo<TResult[]>(() => {
        if (!q || !graph) return [];
        const now = Date.now();
        const state = (hash: string): [string, string] => {
            const s = sessions.find(x => x.hash === hash);
            return s ? (s.state === 'building' ? ['Building', colors.building] : ['Running', colors.running]) : ['Create', '#a199a1'];
        };
        const found: TResult[] = [];
        for (const r of graph.refs.filter(r => r.name.toLowerCase().includes(q)).slice(0, 4)) {
            const head = r.commits[r.commits.length - 1];
            const [right, color] = state(r.head);
            found.push({
                icon: r.kind === 'tag' ? IconTag : IconGitBranch, label: r.name,
                sub: `${short(r.head)} · ${firstLine(head?.message ?? '')}`, right, color,
                open: () => onOpen(r.name, r.head),
            });
        }
        const seen = new Set<string>();
        const commits: { c: IGraphCommit; ref: string }[] = [];
        for (const r of graph.refs) {
            if (r.kind !== 'branch') continue;
            for (const c of r.commits) {
                if (seen.has(c.hash)) continue;
                seen.add(c.hash);
                commits.push({ c, ref: r.name });
            }
        }
        for (const { c, ref } of commits.filter(({ c }) => c.hash.startsWith(q) || c.message.toLowerCase().includes(q)).slice(0, 4)) {
            const [right, color] = state(c.hash);
            found.push({
                icon: IconGitCommit, label: firstLine(c.message), sub: `${short(c.hash)} · on ${ref} · ${rel(hoursAgo(c.committedAt || c.date, now))}`,
                right, color, open: () => onOpen(ref, c.hash),
            });
        }
        if (!found.length && /^[0-9a-f]{4,40}$/.test(q)) {
            found.push({
                icon: IconHistory, label: `Look up ${q.slice(0, 12)} in the history`,
                sub: 'Not a branch or tag head — Polo will find it in the repository', right: 'Create', color: '#a199a1',
                open: () => onLookUp(q),
            });
        }
        if (!found.length) {
            found.push({ icon: IconMoodEmpty, label: 'Nothing matches', sub: 'Try a branch name, a tag, or at least 4 characters of a hash', right: '', color: '#8b828b', open: () => {} });
        }
        return found;
    }, [q, graph, sessions, onOpen, onLookUp]);

    const hi = Math.min(highlighted, Math.max(0, results.length - 1));
    const choose = (r: TResult) => {
        r.open();
        if (r.icon !== IconHistory) onQuery('');
    };

    return <div className="ph-search">
        <div className={`ph-search-box ${q ? '--active' : ''}`}>
            <IconGitCommit className="icon" />
            <input
                ref={inputRef}
                value={query}
                placeholder="Branch, tag or commit hash"
                aria-label="Search a branch, a tag or a commit"
                onChange={e => { onQuery(e.target.value); setHighlighted(0); }}
                onKeyDown={e => {
                    if (e.key === 'ArrowDown') { e.preventDefault(); setHighlighted(Math.min(hi + 1, results.length - 1)); }
                    if (e.key === 'ArrowUp') { e.preventDefault(); setHighlighted(Math.max(hi - 1, 0)); }
                    if (e.key === 'Enter' && results[hi]) choose(results[hi]);
                    if (e.key === 'Escape') { onQuery(''); inputRef.current?.blur(); }
                }} />
            <span className="ph-kbd">{/Mac|iPhone|iPad/.test(navigator.platform) ? '⌘K' : 'Ctrl K'}</span>
        </div>
        {results.length > 0 && <div className="ph-results" role="listbox">
            {results.map((r, i) => {
                const Icon = r.icon;
                return <button key={i} role="option" aria-selected={i === hi} className={`ph-result ${i === hi ? '--hi' : ''}`}
                    onMouseEnter={() => setHighlighted(i)} onClick={() => choose(r)}>
                    <Icon className="icon" />
                    <span className="stack"><span className="label">{r.label}</span><span className="sub">{r.sub}</span></span>
                    <span className="right" style={{ color: r.color }}>{r.right}</span>
                </button>;
            })}
            <span className="ph-results-hint">↵ to open · any commit in the history can be built</span>
        </div>}
    </div>;
};
