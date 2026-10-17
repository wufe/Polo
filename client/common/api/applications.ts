import { IGraph, IGraphCommit, ISession, ISessionLog, IStatusData } from '../state/types';
import { request } from './common';

export type IAPIStatusData = IStatusData;

export function retrieveStatusDataAPI() {
    return request<IAPIStatusData>('GET', `/_polo_/api/status`);
}

export function createNewSessionAPI(applicationName: string, checkout: string) {
    return request<ISession>('POST', `/_polo_/api/session/`, { checkout, applicationName });
}

export function retrieveFailedSessionAPI(uuid: string) {
    return request<ISession>('GET', `/_polo_/api/failed/${uuid}`);
}

export function markFailedSessionAsAcknowledgedAPI(uuid: string) {
    return request<void>('POST', `/_polo_/api/failed/${uuid}/ack`);
}

export function retrieveFailedSessionLogsAPI(uuid: string) {
    return request<ISessionLog[]>('GET', `/_polo_/api/failed/${uuid}/logs`);
}

export function retrieveGraphAPI(applicationName: string) {
    return request<IGraph>('GET', `/_polo_/api/application/${encodeURIComponent(applicationName)}/graph`);
}

export function retrieveCommitAPI(applicationName: string, id: string) {
    return request<IGraphCommit>('GET', `/_polo_/api/application/${encodeURIComponent(applicationName)}/commit/${encodeURIComponent(id)}`);
}

export function fetchApplicationAPI(applicationName: string) {
    return request<void>('POST', `/_polo_/api/application/${encodeURIComponent(applicationName)}/fetch`);
}
