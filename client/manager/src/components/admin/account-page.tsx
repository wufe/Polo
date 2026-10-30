import React, { useEffect, useState } from 'react';
import { APIRequestResult } from '@polo/common/api/common';
import { changePasswordAPI, failure } from '@polo/common/api/users';
import { useMe } from '@polo/common/state/me';
import { IconAlertTriangle, IconCheck } from '../home/icons';
import { Frame } from './frame';
import { APIKeys } from './keys';
import '../home/home.css';
import './admin.css';

const kinds: Record<string, string> = {
    configured: 'You sign in as a user of Polo’s configuration file: your password is changed there (polo hash-password makes its hash), or an admin promotes you into polo.db.',
    token     : 'You signed in with an access token: it is set in Polo’s configuration.',
    oidc      : 'You signed in with your identity provider: your password is kept there.',
};

/** AccountPage is /_polo_/account: who is signed in, and their new password (users of polo.db) */
export const AccountPage = () => {
    const { data: me } = useMe();
    const [current, setCurrent] = useState('');
    const [password, setPassword] = useState('');
    const [again, setAgain] = useState('');
    const [busy, setBusy] = useState(false);
    const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);
    useEffect(() => { document.title = 'Your account · Polo'; }, []);

    const submit = async (e: React.FormEvent) => {
        e.preventDefault();
        if (password !== again) {
            setMessage({ ok: false, text: 'The two new passwords differ.' });
            return;
        }
        setBusy(true);
        const result = await changePasswordAPI(current, password);
        setBusy(false);
        if (result.result === APIRequestResult.SUCCEEDED) {
            setCurrent(''); setPassword(''); setAgain('');
            setMessage({ ok: true, text: 'Your password is changed: your other browsers are signed out, this one stays.' });
        } else {
            setMessage({ ok: false, text: failure(result.reason) });
        }
    };

    return <Frame title="Your account" place="account" me={me}>
        <div className="ph-head">
            <div className="ph-head-text">
                <h1 className="ph-title">{me ? me.name : 'Your account'}</h1>
                {me && <span className="ad-sub">{me.role === 'admin' ? 'An admin' : me.role === 'builder' ? 'A builder' : 'A viewer'} of this Polo.</span>}
                {!me && <span className="ad-sub">Polo is open to everybody: nobody signs in.</span>}
            </div>
        </div>
        {me && me.kind !== 'user' && me.kind && <div className="ph-notice">{kinds[me.kind]}</div>}
        {me?.kind === 'user' && <form className="ad-account" onSubmit={submit}>
            <h2 className="ph-eyebrow">Change your password</h2>
            <label className="ad-field"><span className="ph-eyebrow">Current password</span>
                <input className="ad-input" type="password" autoComplete="current-password" value={current} onChange={e => setCurrent(e.target.value)} /></label>
            <label className="ad-field"><span className="ph-eyebrow">New password</span>
                <input className="ad-input" type="password" autoComplete="new-password" placeholder="10 characters at least" value={password} onChange={e => setPassword(e.target.value)} /></label>
            <label className="ad-field"><span className="ph-eyebrow">New password, again</span>
                <input className="ad-input" type="password" autoComplete="new-password" value={again} onChange={e => setAgain(e.target.value)} /></label>
            {message && <span role="status" className={`ad-message ${message.ok ? '--ok' : '--error'}`}>
                {message.ok ? <IconCheck className="icon" /> : <IconAlertTriangle className="icon" />}{message.text}</span>}
            <div><button className="ad-btn --primary" type="submit" disabled={busy || !current || !password || !again}>Change the password</button></div>
        </form>}
        {me?.kind === 'user' && <APIKeys />}
    </Frame>;
};

export default AccountPage;
