import React, { useEffect, useMemo, useRef, useState } from 'react';
import { IAuthMethods } from '@polo/common/state/me';
import {
    IconAlertCircle, IconArrowRight, IconCheck, IconEye, IconEyeOff, IconKey, IconLock, IconLogin, IconUser, PoloMark,
} from '../home/icons';
import './sign-in.css';

// What a failed sign-in comes back with (?error=…): Polo sends codes, never text
const failures: Record<string, string> = {
    token      : 'That token wasn’t accepted. Check it and try again.',
    password   : 'That name and password weren’t accepted. Check them and try again.',
    expired    : 'The sign-in expired. Try again.',
    refused    : 'The identity provider refused the sign-in.',
    unreachable: 'The identity provider cannot be reached right now.',
    incomplete : 'The sign-in could not be completed. Try again.',
    unverified : 'The sign-in could not be verified. Try again.',
    no_email   : 'The identity provider sent no verified e-mail address.',
    not_allowed: 'This account may not use this Polo.',
    too_many   : 'Too many attempts: wait a moment, then try again.',
    password_change: 'Your password was set by an admin: sign in with it, then choose one of your own.',
};

// What a failed setup answers (reason)
const setupFailures: Record<string, string> = {
    invalid_code : 'That isn’t the code in Polo’s log. Check it and try again.',
    invalid_name : 'A name has 1 to 64 characters, without spaces around it.',
    weak_password: 'A password has 10 characters at least.',
    name_taken   : 'Another user has that name.',
    done         : 'Polo has its admin already: sign in.',
    failed       : 'The admin could not be created: Polo’s log says why.',
    mismatch     : 'The two passwords differ.',
    too_many     : 'Too many attempts: wait a moment, then try again.',
};

type TStatus = 'idle' | 'checking' | 'ok' | 'error';

const noMethods: IAuthMethods = { tokens: true, oidc: false, password: false, setup: false, provider: '' };

/** useMethods reads what Polo offers; on failure, the token form */
function useMethods(title: string) {
    const [methods, setMethods] = useState<IAuthMethods | null>(null);
    useEffect(() => {
        document.title = `${title} · Polo`;
        fetch('/_polo_/auth/methods', { credentials: 'same-origin' })
            .then(r => r.json())
            .then(body => setMethods(body.result))
            .catch(() => setMethods(noMethods));
    }, [title]);
    return methods;
}

/** post sends a form to Polo's sign-in routes, asking for JSON: the next page, or the reason it failed */
async function post(path: string, form: Record<string, string>): Promise<{ next?: string; reason?: string }> {
    try {
        const response = await fetch(path, {
            method: 'POST',
            credentials: 'same-origin',
            headers: { Accept: 'application/json' },
            body: new URLSearchParams(form),
        });
        const body = await response.json().catch(() => ({}));
        return response.ok ? { next: body.result?.next ?? '/_polo_/' } : { reason: body.reason ?? 'failed' };
    } catch {
        // Polo did not answer: the same as a refusal, try again
        return { reason: 'failed' };
    }
}

/** Frame is the sign-in pages: the wordmark on the art, the card beside it */
const Frame = ({ label, children }: { label: string; children: React.ReactNode }) =>
    <div className="si-page" data-screen-label={label}>
        <div className="si-art">
            <PoloMark width={28} />
            <Graph />
            <div className="si-hero">
                <span className="si-wordmark">POLO</span>
                <span className="si-tagline">Every commit, live on demand.</span>
            </div>
        </div>

        <div className="si-side">
            <div className="si-card">{children}</div>
            <div className="si-powered">Powered by&nbsp;<b>@wufe/polo</b></div>
        </div>
    </div>;

/** Field is a labelled input of the sign-in pages; secret ones can be shown */
const Field = (p: {
    id: string; label: string; icon: React.ReactNode; value: string; onChange: (value: string) => void; disabled?: boolean;
    secret?: boolean; error?: boolean; ok?: boolean; placeholder?: string; autoComplete?: string; inputRef?: React.Ref<HTMLInputElement>;
    shake?: number;
}) => {
    const [show, setShow] = useState(false);
    const masked = p.secret && !show;
    const state = p.error ? '--error' : p.ok ? '--ok' : '';
    return <div className="si-field-group">
        <label htmlFor={p.id}>{p.label}</label>
        <div className={`si-field ${state}`} key={p.error ? `shake-${p.shake ?? 0}` : 'field'}>
            {p.icon}
            <input id={p.id} ref={p.inputRef} type={masked ? 'password' : 'text'} value={p.value} disabled={p.disabled}
                onChange={e => p.onChange(e.target.value)} autoComplete={p.autoComplete} spellCheck={false} placeholder={p.placeholder}
                className={masked && p.value ? '--masked' : ''} aria-invalid={p.error} />
            {p.secret && <button type="button" className="si-show" onClick={() => setShow(!show)} title={show ? 'Hide' : 'Show'}
                aria-label={show ? `Hide the ${p.label.toLowerCase()}` : `Show the ${p.label.toLowerCase()}`}>
                {show ? <IconEyeOff className="icon" /> : <IconEye className="icon" />}
            </button>}
        </div>
    </div>;
};

/** Submit is the button of a sign-in form, as its status says */
const Submit = ({ status, empty, label }: { status: TStatus; empty: boolean; label: string }) => {
    const busy = status === 'checking', ok = status === 'ok';
    const button = ok ? { label: 'Signed in', cls: '--ok', icon: <IconCheck className="icon" /> }
        : busy ? { label: 'Checking', cls: '--busy', icon: null }
        : { label, cls: empty ? '--empty' : '', icon: <IconArrowRight className="icon" /> };
    return <button type="submit" className={`si-submit ${button.cls}`} disabled={empty || busy || ok}>
        {busy && <span className="si-spin" />}
        {button.label}
        {button.icon}
    </button>;
};

/** useForm keeps the status of a form, shakes it when refused, and follows Polo to the next page */
function useForm() {
    const [status, setStatus] = useState<TStatus>('idle');
    const [shake, setShake] = useState(0);
    // Why Polo refused the last attempt (too_many: it has to wait)
    const [refusal, setRefusal] = useState<string | null>(null);
    const send = async (path: string, form: Record<string, string>, refused: (reason: string) => void) => {
        if (status === 'checking' || status === 'ok') return;
        setStatus('checking');
        const { next, reason } = await post(path, form);
        if (next) {
            setStatus('ok');
            setTimeout(() => location.assign(next), 450);
            return;
        }
        setStatus('error');
        setShake(s => s + 1);
        setRefusal(reason ?? 'failed');
        refused(reason ?? 'failed');
    };
    return { status, setStatus, shake, send, refusal };
}

/**
 * SignInPage is /_polo_/auth/login (design: Polo Sign In): a name and a password, an access token, or
 * the identity provider (OIDC), then back to where the visit started (?next=, checked by Polo).
 */
export const SignInPage = () => {
    const query = useMemo(() => new URLSearchParams(location.search), []);
    const next = query.get('next') ?? '/_polo_/';
    const failure = query.get('error');
    const detail = query.get('detail');
    const methods = useMethods('Sign in');

    const otherError = failure && failure !== 'token' && failure !== 'password' ? failures[failure] ?? 'The sign-in failed. Try again.' : null;
    const ways = [methods?.password && 'your name and password', methods?.tokens && 'an access token'].filter(Boolean).join(', or ');
    const subtitle = !methods ? ''
        : methods.oidc && ways ? `Continue with ${methods.provider}, or use ${ways}.`
        : methods.oidc ? `Continue with ${methods.provider} to see the sessions.`
        : methods.password ? `Use ${ways} to see the sessions.` : 'Paste your access token to see the sessions.';

    return <Frame label="Sign in">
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
        {methods?.oidc && (methods.password || methods.tokens) && <span className="si-or">or</span>}
        {methods?.password && <PasswordForm next={next} failed={failure === 'password'} />}
        {methods?.password && methods.tokens && <span className="si-or">or</span>}
        {methods?.tokens && <TokenForm next={next} failed={failure === 'token'} focus={!methods.password} />}
        {methods?.setup && <a className="si-link" href="/_polo_/auth/setup">No admin yet? Create it with the code of Polo’s log</a>}
    </Frame>;
};

// What a password of their own answers, when an admin gave them a temporary one
const choiceFailures: Record<string, string> = {
    weak_password: 'A password has 10 characters at least.',
    same_password: 'Choose a password other than the temporary one.',
    mismatch     : 'The two passwords differ.',
    too_many     : 'Too many attempts: wait a moment, then try again.',
};

/** PasswordForm signs a user of Polo in, with their name and password; a temporary password (an
 * admin's) asks for one of their own first */
const PasswordForm = ({ next, failed }: { next: string; failed: boolean }) => {
    const [name, setName] = useState('');
    const [password, setPassword] = useState('');
    const [choosing, setChoosing] = useState(false);
    const [fresh, setFresh] = useState('');
    const [again, setAgain] = useState('');
    const [mismatch, setMismatch] = useState(false);
    const { status, setStatus, shake, send, refusal } = useForm();
    const nameInput = useRef<HTMLInputElement>(null);
    const passwordInput = useRef<HTMLInputElement>(null);
    const freshInput = useRef<HTMLInputElement>(null);
    useEffect(() => { setTimeout(() => nameInput.current?.focus(), 50); }, []);
    useEffect(() => { if (failed) setStatus('error'); }, [failed]);

    const empty = choosing ? !fresh || !again : !name.trim() || !password;
    const error = status === 'error';
    const change = (set: (value: string) => void) => (value: string) => { set(value); setMismatch(false); if (error) setStatus('idle'); };
    const submit = (e: React.FormEvent) => {
        e.preventDefault();
        if (empty) return;
        if (choosing) {
            if (fresh !== again) {
                setMismatch(true);
                setStatus('error');
                return;
            }
            send('/_polo_/auth/password', { name: name.trim(), password, new_password: fresh, next }, () => setTimeout(() => freshInput.current?.focus(), 30));
            return;
        }
        send('/_polo_/auth/password', { name: name.trim(), password, next }, reason => {
            if (reason === 'password_change') {
                setChoosing(true);
                setStatus('idle');
                setTimeout(() => freshInput.current?.focus(), 30);
                return;
            }
            setTimeout(() => {
                passwordInput.current?.focus();
                passwordInput.current?.select();
            }, 30);
        });
    };
    const busy = status === 'checking' || status === 'ok';
    if (choosing) {
        const reason = mismatch ? 'mismatch' : refusal ?? '';
        return <form className="si-form" onSubmit={submit}>
            <span className="si-note">Your password was set by an admin, {name.trim()}: choose one of your own to sign in.</span>
            <Field id="polo-new-password" label="New password" icon={<IconLock className="icon si-key" />} value={fresh} onChange={change(setFresh)}
                disabled={busy} error={error} ok={status === 'ok'} shake={shake} secret autoComplete="new-password" inputRef={freshInput}
                placeholder="10 characters at least" />
            <Field id="polo-new-password-again" label="Again" icon={<IconLock className="icon si-key" />} value={again} onChange={change(setAgain)}
                disabled={busy} error={error} ok={status === 'ok'} shake={shake} secret autoComplete="new-password" />
            {error && <span role="alert" className="si-error"><IconAlertCircle className="icon" />{choiceFailures[reason] ?? failures.password}</span>}
            <Submit status={status} empty={empty} label="Set it and sign in" />
        </form>;
    }
    return <form className="si-form" onSubmit={submit}>
        <Field id="polo-name" label="Name" icon={<IconUser className="icon si-key" />} value={name} onChange={change(setName)}
            disabled={busy} error={error} ok={status === 'ok'} shake={shake} autoComplete="username" inputRef={nameInput} />
        <Field id="polo-password" label="Password" icon={<IconLock className="icon si-key" />} value={password} onChange={change(setPassword)}
            disabled={busy} error={error} ok={status === 'ok'} shake={shake} secret autoComplete="current-password" inputRef={passwordInput} />
        {error && <span role="alert" className="si-error"><IconAlertCircle className="icon" />{refusal === 'too_many' ? failures.too_many : failures.password}</span>}
        <Submit status={status} empty={empty} label="Sign in" />
    </form>;
};

/** TokenForm signs in with an access token (global.auth.tokens) */
const TokenForm = ({ next, failed, focus }: { next: string; failed: boolean; focus: boolean }) => {
    const [token, setToken] = useState('');
    const { status, setStatus, shake, send, refusal } = useForm();
    const input = useRef<HTMLInputElement>(null);
    useEffect(() => { if (focus) setTimeout(() => input.current?.focus(), 50); }, [focus]);
    useEffect(() => { if (failed) setStatus('error'); }, [failed]);

    const empty = !token.trim();
    const error = status === 'error';
    const submit = (e: React.FormEvent) => {
        e.preventDefault();
        if (empty) return;
        send('/_polo_/auth/token', { token: token.trim(), next }, () => setTimeout(() => {
            input.current?.focus();
            input.current?.select();
        }, 30));
    };
    return <form className="si-form" onSubmit={submit}>
        <Field id="polo-token" label="Access token" icon={<IconKey className="icon si-key" />} value={token}
            onChange={value => { setToken(value); if (error) setStatus('idle'); }} disabled={status === 'checking' || status === 'ok'}
            error={error} ok={status === 'ok'} shake={shake} secret autoComplete="current-password" placeholder="polo_••••••••••••" inputRef={input} />
        {error && <span role="alert" className="si-error"><IconAlertCircle className="icon" />{refusal === 'too_many' ? failures.too_many : failures.token}</span>}
        <Submit status={status} empty={empty} label="Sign in" />
    </form>;
};

/**
 * SetupPage is /_polo_/auth/setup: while Polo has no admin, the code Polo printed in its log (and wrote in
 * its folder) creates the first one, who is then signed in. A Polo open to everybody can keep its
 * applications public: the manager asks for a sign-in from then on.
 */
export const SetupPage = () => {
    const methods = useMethods('Create the admin');
    const [code, setCode] = useState('');
    const [name, setName] = useState('');
    const [password, setPassword] = useState('');
    const [again, setAgain] = useState('');
    const [keepPublic, setKeepPublic] = useState(true);
    const [reason, setReason] = useState<string | null>(null);
    const { status, setStatus, shake, send } = useForm();
    const codeInput = useRef<HTMLInputElement>(null);
    useEffect(() => { if (methods?.setup) setTimeout(() => codeInput.current?.focus(), 50); }, [methods]);

    // Open to everybody now: no tokens, no identity provider, no users
    const open = methods && !methods.tokens && !methods.oidc && !methods.password;
    const empty = !code.trim() || !name.trim() || !password || !again;
    const busy = status === 'checking' || status === 'ok';
    const change = (set: (value: string) => void) => (value: string) => { set(value); if (status === 'error') { setStatus('idle'); setReason(null); } };
    const submit = (e: React.FormEvent) => {
        e.preventDefault();
        if (empty) return;
        if (password !== again) {
            setStatus('error');
            setReason('mismatch');
            return;
        }
        send('/_polo_/auth/setup', { code: code.trim(), name: name.trim(), password, public: open && keepPublic ? 'true' : 'false' }, setReason);
    };
    const wrong = (field: 'code' | 'name' | 'password') => status === 'error' && (
        field === 'code' ? reason === 'invalid_code' : field === 'name' ? reason === 'invalid_name' || reason === 'name_taken'
            : reason === 'weak_password' || reason === 'mismatch');

    if (methods && !methods.setup) return <Frame label="Create the admin">
        <div className="si-head">
            <h1>Polo has its admin</h1>
            <span className="si-sub">The setup is done: sign in to manage Polo.</span>
        </div>
        <a className="si-provider" href="/_polo_/auth/login"><IconLogin className="icon" />Sign in</a>
    </Frame>;

    return <Frame label="Create the admin">
        <div className="si-head">
            <h1>Create the admin</h1>
            <span className="si-sub">Polo has no admin yet. Its log has a setup code, written in the file setup-code in Polo’s folder too: it creates the first admin.</span>
        </div>
        <form className="si-form" onSubmit={submit}>
            <Field id="polo-code" label="Setup code" icon={<IconKey className="icon si-key" />} value={code} onChange={change(setCode)}
                disabled={busy} error={wrong('code')} ok={status === 'ok'} shake={shake} placeholder="XXXX-XXXX-XXXX" autoComplete="one-time-code" inputRef={codeInput} />
            <Field id="polo-name" label="Name" icon={<IconUser className="icon si-key" />} value={name} onChange={change(setName)}
                disabled={busy} error={wrong('name')} ok={status === 'ok'} shake={shake} autoComplete="username" />
            <Field id="polo-password" label="Password" icon={<IconLock className="icon si-key" />} value={password} onChange={change(setPassword)}
                disabled={busy} error={wrong('password')} ok={status === 'ok'} shake={shake} secret autoComplete="new-password" placeholder="10 characters at least" />
            <Field id="polo-again" label="Password, again" icon={<IconLock className="icon si-key" />} value={again} onChange={change(setAgain)}
                disabled={busy} error={wrong('password')} ok={status === 'ok'} shake={shake} secret autoComplete="new-password" />
            {open && <label className="si-check">
                <input type="checkbox" checked={keepPublic} onChange={e => setKeepPublic(e.target.checked)} disabled={busy} />
                <span>Keep the applications public<small>Polo is open to everybody now. From now on the manager asks for a sign-in; visitors may still open and watch the sessions, until the Access page says otherwise.</small></span>
            </label>}
            {status === 'error' && reason && <span role="alert" className="si-error"><IconAlertCircle className="icon" />{setupFailures[reason] ?? setupFailures.failed}</span>}
            <Submit status={status} empty={empty} label="Create the admin" />
        </form>
    </Frame>;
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

/** The page of /_polo_/auth/…: the setup of the first admin, else the sign-in */
const AuthPage = () => location.pathname.replace(/\/$/, '') === '/_polo_/auth/setup' ? <SetupPage /> : <SignInPage />;

export default AuthPage;
