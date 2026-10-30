export enum APIRequestResult {
    FAILED    = "failed",
    SUCCEEDED = "succeeded",
}

export enum APIRequestFailReason {
    UNKNOWN      = "unknown-error",
    NOT_FOUND    = "not-found",
    SERVER_ERROR = "server-error",
    UNAUTHORIZED = "unauthorized",
}

export type APIPayload<T = void> = APIFailingPayload | APISucceedingPayload<T>;

export type APIFailingPayload = {
    result: APIRequestResult.FAILED;
    reason?: APIRequestFailReason | string;
}

export type APISucceedingPayload<T = any> = {
    result: APIRequestResult.SUCCEEDED;
    payload: T;
}

/** Thrown by unwrap: TanStack Query treats it as a failed query */
export class APIError extends Error {
    constructor(public reason: APIRequestFailReason | string = APIRequestFailReason.UNKNOWN) {
        super(String(reason));
    }
    get notFound() {
        return this.reason === APIRequestFailReason.NOT_FOUND;
    }
}

/**
 * request calls the Polo API: every answer is {"message", "result"} or {"message", "reason"}.
 * It never throws: failures come back as an APIFailingPayload (404 as NOT_FOUND).
 */
export async function request<T>(method: string, url: string, body?: unknown, headers?: Record<string, string>): Promise<APIPayload<T>> {
    try {
        const response = await fetch(url, {
            method,
            headers: body === undefined ? headers : { 'Content-Type': 'application/json', ...headers },
            body: body === undefined ? undefined : JSON.stringify(body),
            credentials: 'same-origin',
        });
        const data = await response.json().catch(() => ({}));
        if (response.status === 401 && location.pathname.startsWith('/_polo_/') && !location.pathname.startsWith('/_polo_/session/')
            && !location.pathname.startsWith('/_polo_/auth/')) {
            // Signed out (global.auth): the manager goes through the sign-in page again.
            // Not the session pages: visitors may watch a session start there (their role may watch),
            // and the page decides where to go once they may not
            location.href = `/_polo_/auth/login?next=${encodeURIComponent(location.href)}`;
        }
        if (response.ok) {
            return { result: APIRequestResult.SUCCEEDED, payload: data.result as T };
        }
        return {
            result: APIRequestResult.FAILED,
            reason: response.status === 404 ? APIRequestFailReason.NOT_FOUND : (data.reason ?? APIRequestFailReason.SERVER_ERROR),
        };
    } catch (e) {
        return { result: APIRequestResult.FAILED, reason: APIRequestFailReason.UNKNOWN };
    }
}

/** unwrap returns the payload of a successful request, and throws APIError otherwise */
export async function unwrap<T>(payload: Promise<APIPayload<T>>): Promise<T> {
    const result = await payload;
    if (result.result === APIRequestResult.SUCCEEDED) {
        return result.payload;
    }
    throw new APIError(result.reason);
}
