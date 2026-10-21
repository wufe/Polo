import { ISession, ISessionIntegrations, ISessionLog, ISessionStatus, SessionStatus } from '../state/types';
import { request } from './common';

export type IAPISession = ISession;

export interface IAPISessionLogsAndStatus {
    logs: ISessionLog[];
    status: SessionStatus;
}

export type IApiSessionStatus = ISessionStatus;
export type IAPISessionIntegrations = ISessionIntegrations;

export function killSessionAPI(uuid: string) {
    return request<void>('DELETE', `/_polo_/api/session/${uuid}`);
}

export function retrieveSessionAPI(uuid: string) {
    return request<IAPISession>('GET', `/_polo_/api/session/${uuid}`);
}

export function trackSessionAPI(uuid: string) {
    return request<void>('POST', `/_polo_/api/session/${uuid}/track`);
}

/** confirmSessionAPI switches to a session waiting for a confirmation (recycle.replace: confirm) */
export function confirmSessionAPI(uuid: string) {
    return request<void>('POST', `/_polo_/api/session/${uuid}/confirm`);
}

export function untrackSessionAPI() {
    return request<void>('DELETE', `/_polo_/api/session/<none>/track`);
}

export function retrieveSessionStatusAPI(uuid: string) {
    return request<IApiSessionStatus>('GET', `/_polo_/api/session/${uuid}/status`);
}

export function retrieveSessionIntegrationsStatusAPI(uuid: string) {
    return request<IAPISessionIntegrations>('GET', `/_polo_/api/session/${uuid}/status/integrations`);
}

export function retrieveLogsAndStatusAPI(uuid: string, lastUUID: string = "<none>") {
    return request<IAPISessionLogsAndStatus>('GET', `/_polo_/api/session/${uuid}/logs/${lastUUID}`);
}

export function getLogsWSURL(uuid: string) {
    return `/_polo_/api/session/${uuid}/logs`;
}

export interface IAPISessionMetric {
    object  : string;
    duration: number;
}

export function retrieveSessionMetricsAPI(uuid: string) {
    return request<IAPISessionMetric[]>('GET', `/_polo_/api/session/${uuid}/metrics`);
}

export interface IAPISessionHealthcheck {
    enabled      : boolean;
    method       : string;
    url          : string;
    status       : number;
    maxRetries   : number;
    retryInterval: number;
}

export function retrieveSessionHealthcheckAPI(uuid: string) {
    return request<IAPISessionHealthcheck>('GET', `/_polo_/api/session/${uuid}/healthcheck`);
}
