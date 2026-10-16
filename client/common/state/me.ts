import { useQuery } from '@tanstack/react-query';
import { request, unwrap } from '../api/common';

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
