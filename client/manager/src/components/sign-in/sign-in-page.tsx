import React, { useEffect, useMemo, useRef, useState } from 'react';
import { IconAlertCircle, IconArrowRight, IconCheck, IconEye, IconEyeOff, IconKey, IconLogin, PoloMark } from '../home/icons';
import './sign-in.css';

/** What Polo offers (GET /_polo_/auth/methods) */
interface IMethods {
    tokens  : boolean;
    oidc    : boolean;
    provider: string;
}

// What a failed sign-in comes back with (?error=…): Polo sends codes, never text
const failures: Record<string, string> = {
    token      : 'That token wasn’t accepted. Check it and try again.',
    expired    : 'The sign-in expired. Try again.',
    refused    : 'The identity provider refused the sign-in.',
    unreachable: 'The identity provider cannot be reached right now.',
    incomplete : 'The sign-in could not be completed. Try again.',
    unverified : 'The sign-in could not be verified. Try again.',
    no_email   : 'The identity provider sent no verified e-mail address.',
    not_allowed: 'This account may not use this Polo.',
};

type TStatus = 'idle' | 'checking' | 'ok' | 'error';

/**
 * SignInPage is /_polo_/auth/login (design: Polo Sign In): an access token, or the identity
 * provider (OIDC), then back to where the visit started (?next=, checked by Polo).
 */
export const SignInPage = () => {
    const query = useMemo(() => new URLSearchParams(location.search), []);
    const next = query.get('next') ?? '/_polo_/';
    const failure = query.get('error');
    const detail = query.get('detail');
    const [methods, setMethods] = useState<IMethods | null>(null);
    const [token, setToken] = useState('');
    const [show, setShow] = useState(false);
    const [focus, setFocus] = useState(false);
    const [status, setStatus] = useState<TStatus>(failure === 'token' ? 'error' : 'idle');
    const [shake, setShake] = useState(0);
    const input = useRef<HTMLInputElement>(null);

    useEffect(() => {
        document.title = 'Sign in · Polo';
        fetch('/_polo_/auth/methods', { credentials: 'same-origin' })
            .then(r => r.json())
            .then(body => setMethods(body.result))
            .catch(() => setMethods({ tokens: true, oidc: false, provider: '' }));
    }, []);
    useEffect(() => {
        if (methods?.tokens) setTimeout(() => input.current?.focus(), 50);
    }, [methods]);

    const submit = async (e: React.FormEvent) => {
        e.preventDefault();
        if (!token.trim() || status === 'checking' || status === 'ok') return;
        setStatus('checking');
        try {
            const response = await fetch('/_polo_/auth/token', {
                method: 'POST',
                credentials: 'same-origin',
                headers: { Accept: 'application/json' },
                body: new URLSearchParams({ token: token.trim(), next }),
            });
            if (response.ok) {
                const body = await response.json();
                setStatus('ok');
                setTimeout(() => location.assign(body.result?.next ?? '/_polo_/'), 450);
                return;
            }
        } catch {
            // Polo did not answer: the same as a refusal, try again
        }
        setStatus('error');
        setShake(s => s + 1);
        setTimeout(() => {
            input.current?.focus();
            input.current?.select();
        }, 30);
    };

    const busy = status === 'checking', ok = status === 'ok', empty = !token.trim();
    const tokenError = status === 'error';
    const otherError = failure && failure !== 'token' ? failures[failure] ?? 'The sign-in failed. Try again.' : null;
    const subtitle = !methods ? '' : methods.tokens && methods.oidc ? `Continue with ${methods.provider}, or paste an access token.`
        : methods.oidc ? `Continue with ${methods.provider} to see the sessions.` : 'Paste your access token to see the sessions.';
    const field = tokenError ? '--error' : ok ? '--ok' : focus ? '--focus' : '';
    const button = ok ? { label: 'Signed in', cls: '--ok', icon: <IconCheck className="icon" /> }
        : busy ? { label: 'Checking', cls: '--busy', icon: null }
        : { label: 'Sign in', cls: empty ? '--empty' : '', icon: <IconArrowRight className="icon" /> };

    return <div className="si-page" data-screen-label="Sign in">
        <div className="si-art">
            <PoloMark width={28} />
            <Graph />
            <div className="si-hero">
                <span className="si-wordmark">POLO</span>
                <span className="si-tagline">Every commit, live on demand.</span>
            </div>
        </div>

        <div className="si-side">
            <div className="si-card">
                <div className="si-head">
                    <h1>Sign in</h1>
                    <span className="si-sub">{subtitle}</span>
                </div>

                {otherError && <span role="alert" className="si-alert">
                    <IconAlertCircle className="icon" />{otherError}{failure === 'refused' && detail ? ` (${detail})` : ''}
                </span>}

                {methods?.oidc && <a className="si-provider" href={`/_polo_/auth/oidc?next=${encodeURIComponent(next)}`}>
                    <IconLogin className="icon" />Continue with {methods.provider}
                </a>}
                {methods?.oidc && methods.tokens && <span className="si-or">or</span>}

                {methods?.tokens && <form className="si-form" onSubmit={submit}>
                    <div className="si-field-group">
                        <label htmlFor="polo-token">Access token</label>
                        <div className={`si-field ${field}`} key={tokenError ? `shake-${shake}` : 'field'}>
                            <IconKey className="icon si-key" />
                            <input id="polo-token" ref={input} type={show ? 'text' : 'password'} value={token} disabled={busy || ok}
                                onChange={e => { setToken(e.target.value); if (tokenError) setStatus('idle'); }}
                                onFocus={() => setFocus(true)} onBlur={() => setFocus(false)}
                                autoComplete="current-password" spellCheck={false} placeholder="polo_••••••••••••"
                                className={show || empty ? '' : '--masked'} aria-invalid={tokenError} />
                            <button type="button" className="si-show" onClick={() => setShow(!show)} title={show ? 'Hide token' : 'Show token'}
                                aria-label={show ? 'Hide the token' : 'Show the token'}>
                                {show ? <IconEyeOff className="icon" /> : <IconEye className="icon" />}
                            </button>
                        </div>
                        {tokenError && <span role="alert" className="si-error"><IconAlertCircle className="icon" />{failures.token}</span>}
                    </div>
                    <button type="submit" className={`si-submit ${button.cls}`} disabled={empty || busy || ok}>
                        {busy && <span className="si-spin" />}
                        {button.label}
                        {button.icon}
                    </button>
                </form>}
            </div>

            <div className="si-powered">Powered by&nbsp;<b>@wufe/polo</b></div>
        </div>
    </div>;
};

/** The branches of a repository, drawn behind the wordmark: lanes leave main, and merge back */
const Graph = () => {
    const { segs, dots, rings } = useMemo(graph, []);
    return <div className="si-graph" aria-hidden="true">
        {segs.map((s, i) => <span key={'s' + i} className="si-seg" style={{
            left: s.left, top: s.top, width: s.w, height: s.h, borderColor: s.color, borderWidth: s.bw, borderRadius: s.r,
        }} />)}
        {dots.map((d, i) => <span key={'d' + i} className="si-dot" style={{ left: d.left, top: d.top, width: d.size, height: d.size, background: d.fill, borderColor: d.color }} />)}
        {rings.map((g, i) => <span key={'g' + i} className={`si-ring ${g.building ? '--building' : ''}`} style={{ left: g.left, top: g.top, borderColor: g.color }} />)}
    </div>;
};

function graph() {
    const main = 130, r = 12;
    const lanes: { y: number; from: number; to: number | null; color: string; commits: number[]; ring?: number; building?: boolean }[] = [
        { y: 50, from: 8, to: 46, color: '#a796c4', commits: [16, 26, 38] },
        { y: 90, from: 30, to: null, color: '#8fb4c9', commits: [40, 54, 70, 84], ring: 84, building: false },
        { y: 170, from: 18, to: 62, color: '#c9a77d', commits: [28, 44, 54] },
        { y: 210, from: 58, to: null, color: '#a0c49a', commits: [68, 78, 92], ring: 92, building: true },
        { y: 14, from: 64, to: null, color: '#d79aa8', commits: [74, 88] },
    ];
    const segs = [{ left: '0%', top: main + 'px', w: '100%', h: '0px', bw: '2px 0 0 0', r: '0', color: '#5c5560' }];
    const dots = [4, 12, 22, 34, 46, 58, 62, 72, 82, 96].map(x => ({ left: x + '%', top: main + 'px', size: '9px', fill: '#9a929c', color: '#9a929c' }));
    const rings: { left: string; top: string; color: string; building: boolean }[] = [];
    for (const l of lanes) {
        // A border is drawn inside its box: below main, a corner reaches a line's width further down,
        // or its bottom border would sit above the lane it turns into. Lines are 2px: a width that
        // falls on whole device pixels, or corners and lanes would round apart
        const up = l.y < main, top = Math.min(l.y, main), h = Math.abs(main - l.y) + (up ? 0 : 2);
        segs.push({ left: l.from + '%', top: top + 'px', w: r + 'px', h: h + 'px', color: l.color, bw: up ? '2px 0 0 2px' : '0 0 2px 2px', r: up ? `${r}px 0 0 0` : `0 0 0 ${r}px` });
        segs.push({
            left: `calc(${l.from}% + ${r - 1}px)`, top: l.y + 'px', h: '0px', bw: '2px 0 0 0', r: '0', color: l.color,
            w: l.to == null ? `calc(${100 - l.from}% - ${r - 1}px)` : `calc(${l.to - l.from}% - ${2 * r - 2}px)`,
        });
        if (l.to != null) segs.push({ left: `calc(${l.to}% - ${r}px)`, top: top + 'px', w: r + 'px', h: h + 'px', color: l.color, bw: up ? '2px 2px 0 0' : '0 2px 2px 0', r: up ? `0 ${r}px 0 0` : `0 0 ${r}px 0` });
        for (const x of l.commits) dots.push({ left: x + '%', top: l.y + 'px', size: x === l.ring ? '12px' : '9px', fill: x === l.ring ? '#f2f0f2' : l.color, color: l.color });
        if (l.ring) rings.push({ left: l.ring + '%', top: l.y + 'px', color: l.building ? '#dcd7dc' : '#8fc79c', building: !!l.building });
    }
    return { segs, dots, rings };
}

export default SignInPage;
