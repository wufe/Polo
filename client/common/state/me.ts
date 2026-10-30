import { useQuery } from '@tanstack/react-query';
import { APIError, APIRequestFailReason, request, unwrap } from '../api/common';

export interface IMe {
    name: string;
    role: 'admin' | 'builder' | 'viewer';
    /** What signed them in: a user of polo.db (who changes their password in the account page), of the configuration, a token, OIDC */
    kind?: 'user' | 'configured' | 'token' | 'oidc';
}

/** builds tells whether who is signed in may create and delete sessions (everybody when Polo is open) */
export const builds = (me: IMe | undefined) => !me || me.role !== 'viewer';

/** What the sign-in page offers (GET /_polo_/auth/methods); setup: an admin can be created with the code of Polo's log */
export interface IAuthMethods {
    tokens  : boolean;
    oidc    : boolean;
    password: boolean;
    setup   : boolean;
    provider: string;
}

/** useAuthMethods returns how one signs in to Polo, and whether it waits for its first admin */
export function useAuthMethods() {
    return useQuery({
        queryKey: ['auth-methods'],
        queryFn: async (): Promise<IAuthMethods> => (await (await fetch('/_polo_/auth/methods', { credentials: 'same-origin' })).json()).result,
        staleTime: 60_000,
        retry: false,
        refetchOnWindowFocus: false,
    });
}

/** useMe returns who is signed in (global.auth); nothing when Polo is open to everybody */
export function useMe() {
    return useQuery({
        queryKey: ['me'],
        queryFn: () => unwrap(request<IMe>('GET', '/_polo_/auth/me')),
        staleTime: 5 * 60_000,
        retry: false,
        refetchOnWindowFocus: false,
    });
}

/**
 * useVisitor tells whether whoever looks at the page did not sign in to a Polo that asks for it
 * (global.auth): with public_sessions they may only watch sessions start. known is false until
 * Polo answered.
 */
export function useVisitor() {
    const { error, isPending } = useMe();
    return { visitor: isUnauthorized(error), known: !isPending };
}

/** isUnauthorized tells whether a failed query needed a sign-in */
export function isUnauthorized(error: unknown) {
    return error instanceof APIError && error.reason === APIRequestFailReason.UNAUTHORIZED;
}
