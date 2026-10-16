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
    configuration    : { isDefault: boolean };
    killReason       : SessionKillReason;
    replacedBy       : string;
    permalink        : string;
    smartURL         : string;
    forwardLink      : string;
    integrations     : ISessionIntegrations;
    variables?       : Record<string, string>;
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
}

export interface IManagerConfiguration {
    advancedTerminalOutput: boolean;
    integrationsPublicURL : string;
}
