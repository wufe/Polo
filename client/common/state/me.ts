import { useQuery } from '@tanstack/react-query';
import { APIError, APIRequestFailReason, request, unwrap } from '../api/common';

export interface IMe {
    name: string;
    role: 'builder' | 'viewer';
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
