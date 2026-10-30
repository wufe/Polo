import { request } from './common';

export type TRole = 'admin' | 'builder' | 'viewer';

/** A user of polo.db (GET /_polo_/api/users) */
export interface IUser {
    id       : string;
    name     : string;
    role     : TRole;
    disabled : boolean;
    createdAt: string;
    updatedAt: string;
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
export const addUserAPI = (user: { name: string; password: string; role: TRole }) => request<IUser>('POST', '/_polo_/api/users', user);
export const updateUserAPI = (id: string, change: { role?: TRole; disabled?: boolean; password?: string }) =>
    request<IUser>('PATCH', `/_polo_/api/users/${encodeURIComponent(id)}`, change);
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
    invalid_role  : 'A role is admin, builder or viewer.',
    name_taken    : 'Another user has that name.',
    last_admin    : 'The last admin stays an admin: make another one first.',
    wrong_password: 'That is not your current password.',
    too_many      : 'Too many attempts: wait a moment, then try again.',
    not_a_user    : 'Your password is not kept by Polo.',
};

export const failure = (reason: string | undefined) => (reason && userFailures[reason]) || 'That did not work: Polo’s log says why.';
