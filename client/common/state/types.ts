// Plain types of what the API returns (the MobX-State-Tree models they replace had the same fields)
import { SessionKillReason, SessionStatus } from './session-enums';

export { SessionKillReason, SessionStatus };

export enum SessionLogType {
    TRACE    = 'trace',
    DEBUG    = 'debug',
    INFO     = 'info',
    WARN     = 'warn',
    ERROR    = 'error',
    CRITICAL = 'critical',
    STDOUT   = 'stdout',
    STDERR   = 'stderr',
    STDIN    = 'stdin',
}

export interface ISessionLog {
    when   : string;
    uuid   : string;
    type   : SessionLogType;
    message: string;
}

export interface ITiltDashboard {
    id : string;
    url: string;
}

export interface ISessionIntegrations {
    tilt: { dashboards: ITiltDashboard[] };
}

export interface ISession {
    uuid             : string;
    displayName      : string;
    alias            : string;
    target           : string;
    port             : number;
    applicationName  : string;
    status           : SessionStatus;
    createdAt        : string;
    commitID         : string;
    commitMessage    : string;
    commitAuthorName : string;
    commitAuthorEmail: string;
    commitDate       : string;
    checkout         : string;
    age              : number;
    folder           : string;
    replacesSessions?: string[];
    /** Set by the client: the alive session replacing this one, if any */
    beingReplacedBy? : ISession;
    configuration    : { isDefault: boolean; watch?: boolean };
    killReason       : SessionKillReason;
    replacedBy       : string;
    /** Built, it waits for a builder to switch to it (recycle.replace: confirm) */
    awaitingConfirmation?: boolean;
    /** The session waiting for a confirmation to replace this one */
    pendingReplacement?: string;
    permalink        : string;
    smartURL         : string;
    forwardLink      : string;
    integrations     : ISessionIntegrations;
    variables?       : Record<string, string>;
    /** How long each step of the build took (ms) */
    metrics?         : { object: string; duration: number }[];
}

export interface ICheckoutObject {
    name       : string;
    hash       : string;
    author     : string;
    authorEmail: string;
    date       : string;
    message    : string;
}

export interface IApplicationNotification {
    uuid       : string;
    type       : string;
    permanent  : boolean;
    level      : string;
    description: string;
    createdAt  : string;
}

export interface IApplicationConfiguration {
    id                   : string;
    name                 : string;
    hash                 : string;
    remote               : string;
    target               : string;
    host                 : string;
    isDefault            : boolean;
    /** The hosts it is the default one on (default_hosts), absent when none */
    defaultHosts?        : string[];
    maxConcurrentSessions: number;
}

export interface IApplication {
    filename     : string;
    status       : string;
    configuration: IApplicationConfiguration;
    folder       : string;
    branchesMap  : Record<string, ICheckoutObject>;
    tagsMap      : Record<string, ICheckoutObject>;
    notifications: IApplicationNotification[];
}

/** A commit of the graph: committedAt places it in time */
export interface IGraphCommit {
    hash       : string;
    message    : string;
    author     : string;
    authorEmail: string;
    date       : string;
    committedAt: string;
    merge      : boolean;
    /** Only for an application with paths: whether the commit changes something there */
    touchesPaths?: boolean;
    /** Only for an application with watch_ignore: whether the commit changes only files it lists (under the paths) */
    watchIgnored?: boolean;
}

/** A branch or a tag with its recent commits, oldest first (GET .../graph) */
export interface IGraphRef {
    name    : string;
    kind    : 'branch' | 'tag';
    head    : string;
    main    : boolean;
    watched : boolean;
    /** The main branch contains the head (a tag: it is on main) */
    merged  : boolean;
    mergedAt: string;
    /** The commit of main the branch started from, when found */
    fork    : string;
    more    : boolean;
    commits : IGraphCommit[];
}

export interface IGraph {
    application: string;
    main       : string;
    fetchedAt  : string | null;
    refs       : IGraphRef[];
    /** The folders the sessions get, when not the whole repository */
    paths?     : string[];
    /** The files whose changes don't build a watched branch again (gitignore patterns) */
    watchIgnore?: string[];
}

export interface IStatusData {
    applications: IApplication[];
    sessions    : ISession[];
    failures    : { acknowledged: ISession[]; unacknowledged: ISession[] };
}

export interface ISessionStatus {
    status    : SessionStatus;
    age       : number;
    killReason: SessionKillReason;
    replacedBy: string;
    awaitingConfirmation?: boolean;
    pendingReplacement?  : string;
    /** What the session replacing this one does (the helper shows it: helper.activity) */
    activity?: ISessionActivity;
}

/**
 * ISessionActivity is what the session replacing another does: building (its start commands),
 * starting (its health check), switching (the other stops first), waiting (for a builder to
 * switch to it), live (it serves) or failed
 */
export interface ISessionActivity {
    kind: 'building' | 'starting' | 'switching' | 'waiting' | 'live' | 'failed';
    /** Its UUID, for who may watch it */
    session?: string;
    commitID: string;
    commitMessage?: string;
    /** Seconds since it started */
    seconds: number;
    /** The start command it runs (who may watch it): the step-th of steps, its program */
    step?: number;
    steps?: number;
    command?: string;
}

export interface IManagerConfiguration {
    advancedTerminalOutput: boolean;
    integrationsPublicURL : string;
}
