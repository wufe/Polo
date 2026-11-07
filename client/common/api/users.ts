import { request } from './common';

export type TRole = 'admin' | 'builder' | 'viewer';

/** A browser a user is signed in with */
export interface IBrowser {
    id        : string;
    userAgent : string;
    address   : string;
    signedInAt: string;
    lastSeenAt: string;
    /** The browser that asks */
    current   : boolean;
}

/** A user of polo.db (GET /_polo_/api/users) */
export interface IUser {
    id               : string;
    name             : string;
    role             : TRole;
    disabled         : boolean;
    createdAt        : string;
    updatedAt        : string;
    /** Their last request with a cookie (null: never) */
    lastSeenAt       : string | null;
    /** An admin chose it: they choose another at their next sign-in */
    temporaryPassword: boolean;
    disabledAt       : string | null;
    /** The admin who added them ("" when Polo or a command did) */
    createdBy        : string;
    passwordChangedAt: string | null;
    browsers         : IBrowser[];
}

/** A user of the configuration (global.auth.users) that polo.db does not have */
export interface IConfiguredUser {
    name: string;
    role: TRole;
}

export interface IUsers {
    users            : IUser[];
    configured       : IConfiguredUser[];
    /** The file of global.auth.users ("" when none) */
    configurationFile: string;
    /** The ID of the admin who asks, when a user of polo.db */
    you              : string;
}

export const retrieveUsersAPI = () => request<IUsers>('GET', '/_polo_/api/users');
export const addUserAPI = (user: { name: string; password: string; role: TRole; temporary: boolean }) => request<IUser>('POST', '/_polo_/api/users', user);
export const updateUserAPI = (id: string, change: { role?: TRole; disabled?: boolean; password?: string; temporary?: boolean; signOut?: boolean }) =>
    request<IUser>('PATCH', `/_polo_/api/users/${encodeURIComponent(id)}`, change);
export const signOutBrowserAPI = (id: string, browser: string) =>
    request<null>('DELETE', `/_polo_/api/users/${encodeURIComponent(id)}/sign-ins/${encodeURIComponent(browser)}`);
export const deleteUserAPI = (id: string) => request<null>('DELETE', `/_polo_/api/users/${encodeURIComponent(id)}`);
export const signOutUserAPI = (id: string) => request<null>('DELETE', `/_polo_/api/users/${encodeURIComponent(id)}/sign-ins`);
export const promoteUserAPI = (name: string) =>
    request<{ user: IUser; removed: boolean }>('POST', `/_polo_/api/configured-users/${encodeURIComponent(name)}/promote`);
export const signOutEverybodyAPI = () => request<null>('DELETE', '/_polo_/api/sign-ins');
export const changePasswordAPI = (current: string, password: string) => request<null>('POST', '/_polo_/api/account/password', { current, password });

/** What the reasons of a refusal mean */
export const userFailures: Record<string, string> = {
    invalid_name  : 'A name has 1 to 64 characters, without spaces around it.',
    weak_password : 'A password has 10 characters at least.',
    same_password : 'Choose a password other than the temporary one.',
    invalid_role  : 'A role is admin, builder or viewer.',
    name_taken    : 'Another user has that name.',
    last_admin    : 'The last admin stays an admin: make another one first.',
    wrong_password: 'That is not your current password.',
    too_many      : 'Too many attempts: wait a moment, then try again.',
    not_a_user    : 'Your password is not kept by Polo.',
};

export const failure = (reason: string | undefined) => (reason && userFailures[reason]) || 'That did not work: Polo’s log says why.';

/** An API key of the user (the key itself only when made: revealKeyAPI shows it again) */
export interface IAPIKey {
    id          : string;
    name        : string;
    prefix      : string;
    /** Polo can show the key again (not the keys made before it kept them) */
    kept        : boolean;
    capabilities: string[];
    /** Empty: every application */
    applications: string[];
    createdAt   : string;
    lastUsedAt  : string | null;
    expiresAt   : string | null;
    key?        : string;
}

export interface IAPIKeys {
    keys        : IAPIKey[];
    /** What the user may give a key: what their role has somewhere, and manager */
    capabilities: string[];
    applications: string[];
    /** Polo serves its MCP server (global.mcp.enabled) */
    mcp         : boolean;
}

export const retrieveKeysAPI = () => request<IAPIKeys>('GET', '/_polo_/api/account/keys');
export const addKeyAPI = (key: { name: string; capabilities: string[]; applications: string[]; expiresInDays: number }) =>
    request<IAPIKey>('POST', '/_polo_/api/account/keys', key);
export const deleteKeyAPI = (id: string) => request<null>('DELETE', `/_polo_/api/account/keys/${encodeURIComponent(id)}`);
export const revealKeyAPI = (id: string) => request<{ key: string }>('GET', `/_polo_/api/account/keys/${encodeURIComponent(id)}/key`);

/** What each capability lets do, for the pages */
export const capabilityText: Record<string, string> = {
    use          : 'Use its sessions',
    watch        : 'Watch sessions start',
    helper       : 'The session helper',
    logs         : 'The application’s own logs',
    build        : 'Start, stop, switch sessions; fetch',
    read_notes   : 'Read review notes',
    write_notes  : 'Write review notes',
    reply_notes  : 'Reply to review notes',
    resolve_notes: 'Resolve review notes',
    delete_notes : 'Delete review notes',
    manager      : 'The manager: status, events, graphs',
};

/** The capabilities in groups, as the pages show them */
export const capabilityGroups: { title: string; capabilities: string[] }[] = [
    { title: 'Sessions', capabilities: ['use', 'watch', 'helper', 'logs', 'build'] },
    { title: 'Review notes', capabilities: ['read_notes', 'write_notes', 'reply_notes', 'resolve_notes', 'delete_notes'] },
    { title: 'Polo', capabilities: ['manager'] },
];

Object.assign(userFailures, {
    invalid_key_name    : 'A key has a name of 1 to 64 characters.',
    invalid_capabilities: 'A key has at least one capability, among the ones your role has.',
    invalid_application : 'There is no application of that name.',
    key_not_kept        : 'Polo keeps only the hash of this key: it was made before Polo kept the keys, or with another cookie_secret.',
});

/** What a role may at a level (the applications', or every application's), and where it comes from */
export interface IRoleAccess {
    capabilities: string[];
    /** application, global, setup (the default of anonymous the setup chose), default */
    source      : string;
    /** This level says it itself */
    set         : boolean;
}

export interface IApplicationAccess {
    name    : string;
    file    : string;
    roles   : Record<string, IRoleAccess>;
    branches: { test: string; roles?: Record<string, string[]> }[];
    /** A template: its sub-applications inherit its roles */
    isTemplate?: boolean;
    /** The template of a sub-application, and its folder */
    template?  : string;
    folder?    : string;
}

export interface IAccess {
    roles       : string[];
    capabilities: string[];
    global      : IApplicationAccess;
    applications: IApplicationAccess[];
    /** Who has each role (admin too): the people who sign in with it, the tokens of the configuration */
    members     : Record<string, { people: number; tokens: number }>;
}

/** A change of roles: a list sets a role there, null gives it back to the level above */
export type TRolesChange = Record<string, string[] | null>;

export const retrieveAccessAPI = () => request<IAccess>('GET', '/_polo_/api/access');
export const setApplicationAccessAPI = (name: string, roles: TRolesChange) =>
    request<IAccess>('PUT', `/_polo_/api/access/applications/${encodeURIComponent(name)}`, { roles });
export const setGlobalAccessAPI = (roles: TRolesChange) => request<IAccess>('PUT', '/_polo_/api/access/global', { roles });
