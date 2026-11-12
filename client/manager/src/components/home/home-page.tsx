import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { APIError, APIRequestResult } from '@polo/common/api/common';
import { retrieveCommitAPI } from '@polo/common/api/applications';
import { useClipboard } from '@polo/common/components/hooks/use-clipboard';
import { can, useAuthMethods, useMe, useVisitor } from '@polo/common/state/me';
import { useFetchApplication, useGraph, useSessionActions, useStatus } from '@polo/common/state/queries';
import { IGraphCommit, ISession } from '@polo/common/state/types';
import { Board } from './board';
import {
    IconAlertTriangle, IconArrowRight, IconArrowsExchange, IconBox, IconBrandGit, IconCheck, IconClockOff, IconFileText, IconLogin,
    IconShield, IconTrash, IconX,
} from './icons';
import { MenuTarget, SessionMenu } from './menu';
import { boardRows, boardSession, colors, IBoardSession, refModels, short } from './model';
import { SearchBox } from './search';
import { Sheet, TSheet } from './sheet';
import { Sidebar } from './sidebar';
import { showToast, Toast } from './toast';
import { TopBar } from './top-bar';
import './home.css';

const selectedApplicationKey = 'selected-application-name';
const none: ISession[] = [];

const readStorage = (key: string) => {
    try {
        return localStorage.getItem(key);
    } catch {
        return null;
    }
};
const writeStorage = (key: string, value: string) => {
    try {
        localStorage.setItem(key, value);
    } catch {
        // Private windows may refuse: the choice is only not remembered
    }
};

export const HomePage = () => {
    const navigate = useNavigate();
    const copy = useClipboard();
    const { data: status, dataUpdatedAt } = useStatus();
    const { data: me } = useMe();
    const actions = useSessionActions();
    const fetchApplication = useFetchApplication();
    const { data: methods } = useAuthMethods();
    // The navigation of the manager: the sessions, and the administration for admins
    const sidebar = true;

    const applications = status?.applications ?? [];
    // The application chosen in this page, else the one of this host (default_hosts: dev.example.com is
    // its application, as for the proxy), else the one chosen last on this host, else the default one
    const [chosenName, setChosenName] = useState<string | null>(null);
    const [storedName] = useState<string | null>(() => readStorage(selectedApplicationKey));
    const byName = (n: string | null) => applications.find(a => a.configuration.name === n);
    const hostApplication = applications.find(a => a.configuration.defaultHosts?.includes(location.hostname));
    const defaultApplication = hostApplication ?? applications.find(a => a.configuration.isDefault);
    const application = byName(chosenName) ?? hostApplication ?? byName(storedName) ?? defaultApplication ?? applications[0];
    const name = application?.configuration.name;
    const { data: graph, error: graphError } = useGraph(name);
    // Who may build in this application (its roles)
    const builder = can(me, name, 'build');
    // Who may dismiss its failures: whoever signed in, as opening a failure acknowledges it for them
    const { visitor } = useVisitor();

    const [now, setNow] = useState(() => Date.now());
    useEffect(() => {
        const interval = setInterval(() => setNow(Date.now()), 1000);
        return () => clearInterval(interval);
    }, []);

    const [view, setView] = useState<'Branches' | 'Tags'>('Branches');
    const [liveOnly, setLiveOnly] = useState(false);
    const [prefix, setPrefix] = useState<string | null>(null);
    const [showOld, setShowOld] = useState(false);
    const [sheet, setSheet] = useState<TSheet | null>(null);
    const [menu, setMenu] = useState<MenuTarget | null>(null);
    const [fetching, setFetching] = useState(false);
    const [dismissing, setDismissing] = useState(false);
    const searchRef = useRef<HTMLInputElement>(null);
    const [query, setQuery] = useState('');

    const sessions = status?.sessionsByApplicationName[name ?? ''] ?? none;
    const failures = status?.failuresByApplicationName[name ?? ''];
    const unacknowledged = failures?.unacknowledged ?? none;
    const allFailures = useMemo(() => [...(failures?.unacknowledged ?? []), ...(failures?.acknowledged ?? [])]
        .sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt)), [failures]);
    const boardSessions = useMemo(() => sessions.map(s => boardSession(s, sessions, now, dataUpdatedAt)), [sessions, now, dataUpdatedAt]);
    const max = application?.configuration.maxConcurrentSessions || 10;
    const full = sessions.length >= max;

    const models = useMemo(() => graph ? refModels({ graph, sessions: boardSessions, failures: unacknowledged, view, now }) : [],
        [graph, boardSessions, unacknowledged, view, now]);
    const branchModels = useMemo(() => graph && view === 'Tags'
        ? refModels({ graph, sessions: boardSessions, failures: unacknowledged, view: 'Branches', now })
        : models, [graph, models, view]);
    const board = useMemo(() => boardRows({ models, view, liveOnly, prefix, showOld, dismissable: !visitor }),
        [models, view, liveOnly, prefix, showOld, visitor]);

    useSessionToasts(name, sessions, unacknowledged, uuid => navigate(`/_polo_/session/failing/${uuid}`));
    useApplicationToasts(application);

    // The fetch button spins until the graph says the remote was fetched again
    const fetchedAt = graph?.fetchedAt ?? null;
    useEffect(() => setFetching(false), [fetchedAt]);
    useEffect(() => {
        if (!fetching) return;
        const timeout = setTimeout(() => setFetching(false), 20_000);
        return () => clearTimeout(timeout);
    }, [fetching]);

    const selectApplication = (appName: string) => {
        setChosenName(appName);
        writeStorage(selectedApplicationKey, appName);
        setSheet(null);
        setPrefix(null);
    };

    const enter = useCallback(async (s: IBoardSession) => {
        showToast({ icon: IconLogin, color: '#8fc79c', text: `Attached to ${s.name}. Opening the app…` });
        const result = await actions.track(s.uuid);
        if (result.result === APIRequestResult.SUCCEEDED) location.href = '/';
    }, [actions]);
    const watch = useCallback((s: IBoardSession) => navigate(`/_polo_/session/${s.uuid}/`), [navigate]);
    // A session waiting for a confirmation: the running one stops, then it starts (its build page follows)
    const switchTo = useCallback(async (s: IBoardSession) => {
        const result = await actions.confirm(s.uuid);
        if (result.result === APIRequestResult.SUCCEEDED) {
            showToast({ icon: IconArrowsExchange, color: colors.waiting, text: `Switching ${s.name} to ${s.sha}: the running session stops, then this one starts.` });
            navigate(`/_polo_/session/${s.uuid}/`);
        } else {
            showToast({ icon: IconAlertTriangle, color: '#e07a6c', text: `${s.name} could not switch to ${s.sha}.` });
        }
    }, [actions, navigate]);
    const logs = useCallback((uuid: string) => navigate(`/_polo_/session/${uuid}/logs`), [navigate]);
    const json = useCallback((uuid: string) => window.open(`/_polo_/api/session/${uuid}`, '_blank'), []);
    const openFailure = useCallback((f: ISession) => navigate(`/_polo_/session/failing/${f.uuid}`), [navigate]);
    // Dismissed failures are acknowledged: they leave the board, the failures list of the top bar keeps them
    const dismiss = useCallback(async (list: ISession[]) => {
        if (!list.length) return;
        setDismissing(true);
        const results = await actions.acknowledgeFailures(list.map(f => f.uuid));
        setDismissing(false);
        const kept = results.filter(r => r.result !== APIRequestResult.SUCCEEDED).length;
        const done = list.length - kept;
        if (kept) {
            showToast({ icon: IconAlertTriangle, color: '#e07a6c', text: `${kept} of ${list.length} failed builds could not be dismissed.` });
        } else {
            showToast({ icon: IconX, color: '#bbb4bb', text: `${done === 1 ? 'Failed build' : `${done} failed builds`} dismissed. The failures list, top right, keeps ${done === 1 ? 'it' : 'them'}.` });
        }
    }, [actions]);
    const copyLink = useCallback((label: string, path: string) => {
        copy(`${location.origin}${path}`);
        showToast({ icon: IconCheck, color: '#8fc79c', text: `${label} copied: ${path}` });
    }, [copy]);
    const kill = useCallback(async (s: IBoardSession) => {
        deleted.add(s.uuid);
        const result = await actions.kill(s.uuid);
        if (result.result === APIRequestResult.SUCCEEDED) {
            showToast({ icon: IconTrash, color: '#e07a6c', text: `Session ${s.id} deleted.` });
        } else {
            showToast({ icon: IconAlertTriangle, color: '#e07a6c', text: `Session ${s.id} could not be deleted.` });
        }
    }, [actions]);
    const create = useCallback(async (checkout: string, label: string, hash: string) => {
        if (!name) return;
        const result = await actions.create(name, checkout);
        if (result.result !== APIRequestResult.SUCCEEDED) {
            showToast({ icon: IconAlertTriangle, color: '#e07a6c', text: result.reason ? String(result.reason).replace(/^Error requesting new session: /, '') : 'The session could not be created.' });
            return;
        }
        const session = result.payload;
        // Polo answers with the session of the commit when there is one already
        if (session.status !== 'starting') {
            showToast({ icon: IconCheck, color: '#8fc79c', text: `${session.displayName} is already running at ${short(session.commitID)}.` });
            return;
        }
        showToast({ icon: IconBox, color: '#dcd7dc', text: `Building ${label} at ${short(hash)}…` });
    }, [actions, name, navigate]);
    const fetchNow = () => {
        if (!name || fetching) return;
        setFetching(true);
        fetchApplication.mutate(name, { onError: () => setFetching(false) });
    };
    const openSheet = useCallback((ref: string | null, hash: string, commit?: IGraphCommit) => {
        setMenu(null);
        setSheet({ ref, hash, commit });
    }, []);
    const lookUp = useCallback(async (id: string) => {
        if (!name) return;
        const result = await retrieveCommitAPI(name, id);
        if (result.result === APIRequestResult.SUCCEEDED) {
            setQuery('');
            openSheet(null, result.payload.hash, result.payload);
        } else {
            showToast({ icon: IconAlertTriangle, color: '#e07a6c', text: `No commit ${id} in the repository.` });
        }
    }, [name, openSheet]);

    // ⌘K searches, Escape closes what is open, Enter does what the sheet offers first
    const primary = useRef<(() => void) | null>(null);
    useEffect(() => {
        if (!sheet) primary.current = null;
    }, [sheet]);
    useEffect(() => {
        const onKey = (e: KeyboardEvent) => {
            if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
                e.preventDefault();
                searchRef.current?.focus();
            }
            if (e.key === 'Escape') {
                setSheet(null);
                setMenu(null);
                setQuery('');
            }
            const target = e.target as HTMLElement;
            if (e.key === 'Enter' && primary.current && !menu && !/^(INPUT|TEXTAREA|SELECT|BUTTON|A)$/.test(target.tagName)) {
                e.preventDefault();
                primary.current();
            }
        };
        window.addEventListener('keydown', onKey);
        return () => window.removeEventListener('keydown', onKey);
    }, [menu]);

    if (!status) return <div className="ph" />;

    return <div className="ph" data-screen-label="Manager">
        {sidebar && <Sidebar me={me ?? null} active="sessions" />}
        <div className="ph-main">
            <TopBar
                sidebar={sidebar}
                me={me ?? null}
                applications={applications}
                application={application}
                defaultApplication={defaultApplication}
                sessionsByApplication={status.sessionsByApplicationName}
                failures={allFailures}
                unacknowledged={unacknowledged}
                alive={sessions.length}
                max={max}
                fetchedAt={fetchedAt}
                fetching={fetching}
                canFetch={builder}
                now={now}
                onSelectApplication={selectApplication}
                onOpenFailure={openFailure}
                onDismissAll={visitor ? undefined : () => dismiss(unacknowledged)}
                dismissing={dismissing}
                onFetch={fetchNow} />

            <div className="ph-content">
                {methods?.setup && builder && <a className="ph-notice ph-setup" href="/_polo_/auth/setup">
                    <IconShield className="icon" />
                    <span className="grow">No admin yet: Polo’s log has the code that creates one.</span>
                    <span className="ph-setup-go">Create the admin<IconArrowRight className="icon" /></span>
                </a>}
                {!application && <div className="ph-empty">No applications are configured.</div>}
                {application && <>
                    <div className="ph-head">
                        <div className="ph-head-text">
                            <h1 className="ph-title">{application.configuration.name}</h1>
                            <div className="ph-meta">
                                <span><IconFileText className="icon" size={14} />{application.filename}</span>
                                {application.configuration.remote && <span className="remote"><IconBrandGit className="icon" size={14} />{application.configuration.remote}</span>}
                            </div>
                        </div>
                        <SearchBox
                            inputRef={searchRef}
                            query={query}
                            onQuery={setQuery}
                            graph={graph}
                            sessions={boardSessions}
                            onOpen={openSheet}
                            onLookUp={lookUp} />
                    </div>

                    <Board
                        graph={graph}
                        graphError={graphError ? (graphError instanceof APIError ? String(graphError.reason) : String(graphError)) : null}
                        models={models}
                        branchModels={branchModels}
                        rows={board.rows}
                        height={board.height}
                        liveRows={board.liveRows}
                        view={view}
                        liveOnly={liveOnly}
                        prefix={prefix}
                        showOld={showOld}
                        selectedRef={sheet?.ref ?? null}
                        builder={builder}
                        now={now}
                        onView={v => { setView(v); setSheet(null); }}
                        onLiveOnly={() => setLiveOnly(!liveOnly)}
                        onPrefix={setPrefix}
                        onShowOld={() => setShowOld(!showOld)}
                        onOpen={openSheet}
                        onEnter={enter}
                        onWatch={watch}
                        onSwitch={switchTo}
                        onFailure={openFailure}
                        onDismiss={dismiss}
                        dismissing={dismissing}
                        onMenu={setMenu} />
                </>}
                <a className="ph-powered" target="_blank" rel="noreferrer" href="https://github.com/wufe/polo">Powered by&nbsp;<b>@wufe/polo</b></a>
            </div>
        </div>

        {sheet && graph && <Sheet
            sheet={sheet}
            graph={graph}
            sessions={boardSessions}
            failures={allFailures}
            full={full}
            builder={builder}
            primary={primary}
            onClose={() => setSheet(null)}
            onSelect={openSheet}
            onEnter={enter}
            onWatch={watch}
            onSwitch={switchTo}
            onLogs={logs}
            onJSON={json}
            onKill={kill}
            onCreate={create}
            onCopy={copyLink}
            onFailure={openFailure} />}

        {menu && <SessionMenu
            target={menu}
            sessions={boardSessions}
            failures={allFailures}
            graph={graph}
            builder={builder}
            onClose={() => setMenu(null)}
            onEnter={enter}
            onSwitch={switchTo}
            onCopy={copyLink}
            onOpen={openSheet}
            onLogs={logs}
            onJSON={json}
            onKill={kill}
            onFailure={openFailure}
            onDismiss={visitor ? undefined : f => dismiss([f])} />}

        <Toast />
    </div>;
};


// The sessions deleted from this page: their end needs no other toast
const deleted = new Set<string>();

/** useSessionToasts tells what happened to the sessions of the application while the page is open */
function useSessionToasts(application: string | undefined, sessions: ISession[], failures: ISession[], onFailure: (uuid: string) => void) {
    const previous = useRef<{ application?: string; sessions: Map<string, ISession> } | null>(null);
    // Old session → its replacement, as long as the hot swap lasts
    const replacements = useRef(new Map<string, ISession>());
    const swapped = useRef(new Set<string>());
    useEffect(() => {
        const current = new Map(sessions.map(s => [s.uuid, s]));
        for (const s of sessions) for (const old of s.replacesSessions ?? []) replacements.current.set(old, s);
        const before = previous.current;
        previous.current = { application, sessions: current };
        if (!before || before.application !== application) return;
        const hotSwap = (s: ISession) => {
            if (swapped.current.has(s.uuid)) return;
            swapped.current.add(s.uuid);
            showToast({ icon: IconArrowsExchange, color: '#8fc79c', text: `${s.displayName} hot-swapped to ${short(s.commitID)}. Visitors move over on their next page load.` });
        };
        const isReplacement = (s: ISession) => !!s.replacesSessions?.length || Array.from(replacements.current.values()).some(r => r.uuid === s.uuid);
        for (const s of sessions) {
            const was = before.sessions.get(s.uuid);
            if (was && was.status === 'starting' && s.status === 'started') {
                if (isReplacement(s)) hotSwap(s);
                else showToast({ icon: IconCheck, color: '#8fc79c', text: `${s.displayName} is up and passed its health check.` });
            }
        }
        for (const [uuid, was] of before.sessions) {
            if (current.has(uuid) || deleted.delete(uuid)) continue;
            const replacement = replacements.current.get(uuid);
            if (replacement) {
                replacements.current.delete(uuid);
                const now = current.get(replacement.uuid);
                if (now?.status === 'started') hotSwap(now);
                continue;
            }
            if (failures.some(f => f.uuid === uuid)) {
                showToast({
                    icon: IconAlertTriangle, color: '#e07a6c', text: `${was.displayName} failed to start. See the error`,
                    onClick: () => onFailure(uuid),
                });
            } else if (was.status === 'started' && was.age >= 0 && was.age <= 20) {
                showToast({ icon: IconClockOff, color: '#e07a6c', text: `${was.displayName} expired after a while without visits.` });
            } else if (was.status === 'started') {
                showToast({ icon: IconClockOff, color: '#e07a6c', text: `${was.displayName} stopped.` });
            }
        }
    }, [application, sessions, failures]);
}

/** useApplicationToasts shows the problems of the application (a fetch failing, say) once each */
function useApplicationToasts(application: { notifications: { uuid: string; description: string; level: string }[] } | undefined) {
    const shown = useRef(new Set<string>());
    const signature = (application?.notifications ?? []).map(n => n.uuid).join(',');
    useEffect(() => {
        for (const n of application?.notifications ?? []) {
            if (shown.current.has(n.uuid)) continue;
            shown.current.add(n.uuid);
            showToast({ icon: IconAlertTriangle, color: n.level === 'critical' ? '#e07a6c' : '#cfa86e', text: n.description.split('\n')[0] });
        }
    }, [signature]);
}

export default HomePage;
