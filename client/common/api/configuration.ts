import { request } from './common';

/** A value of the configuration, keys as in the YAML files */
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export type TConfigurationValue = any;

/** An application of a configuration file (GET /_polo_/api/configuration) */
export interface IConfiguredApplication {
    /** "" for an item without one (Polo leaves it out) */
    name        : string;
    /** Its place in the file's applications */
    index       : number;
    remote      : string;
    isDefault   : boolean;
    defaultHosts: string[];
    /** Polo has it */
    loaded      : boolean;
    /** What Polo runs is what the file says */
    applied     : boolean;
    /** Why Polo leaves it out, or keeps its configuration of before */
    error?      : string;
    warnings    : string[];
}

export interface IConfigurationFile {
    path        : string;
    name        : string;
    version     : string;
    /** It has a global section */
    global      : boolean;
    error?      : string;
    applications: IConfiguredApplication[];
}

export interface IConfiguration {
    files     : IConfigurationFile[];
    globalFile: string;
    /** The applications Polo keeps until it restarts, though no file has them */
    removed   : string[];
    /** How often Polo reads the files again, in seconds */
    interval  : number;
}

/** An application as its file writes it (set), as Polo runs it (effective) and its defaults */
export interface IApplicationConfiguration extends IConfiguredApplication {
    path     : string;
    file     : string;
    version  : string;
    set      : TConfigurationValue;
    effective: TConfigurationValue | null;
    defaults : TConfigurationValue;
    yaml     : string;
}

/** An operation of a JSON Patch (RFC 6902) */
export interface IPatchOperation {
    op    : 'add' | 'remove' | 'replace' | 'move' | 'copy' | 'test';
    path  : string;
    from? : string;
    value?: TConfigurationValue;
}

export const retrieveConfigurationAPI = () => request<IConfiguration>('GET', '/_polo_/api/configuration');
export const retrieveApplicationConfigurationAPI = (name: string) =>
    request<IApplicationConfiguration>('GET', `/_polo_/api/configuration/applications/${encodeURIComponent(name)}`);
export const patchApplicationConfigurationAPI = (name: string, patch: IPatchOperation[], version: string) =>
    request<IApplicationConfiguration>('PATCH', `/_polo_/api/configuration/applications/${encodeURIComponent(name)}`, patch,
        { 'If-Match': `"${version}"` });
export const addApplicationConfigurationAPI = (file: string, application: TConfigurationValue) =>
    request<IApplicationConfiguration>('POST', '/_polo_/api/configuration/applications', { file, application });

/** The global section, as an application's: restart says the file differs from what Polo runs with */
export interface IGlobalConfiguration {
    /** The file of the global section, or the one a change would write it in ("" without any file) */
    path     : string;
    file     : string;
    version  : string;
    /** The files with a global section: the last one replaces the others whole */
    files    : string[];
    set      : TConfigurationValue;
    effective: TConfigurationValue | null;
    defaults : TConfigurationValue;
    yaml     : string;
    warnings : string[];
    restart  : boolean;
}

export const retrieveGlobalConfigurationAPI = () => request<IGlobalConfiguration>('GET', '/_polo_/api/configuration/global');
export const patchGlobalConfigurationAPI = (patch: IPatchOperation[], version: string) =>
    request<IGlobalConfiguration>('PATCH', '/_polo_/api/configuration/global', patch, { 'If-Match': `"${version}"` });

/** A way to build and run an application that Detect suggests from the files of its folder */
export interface IPreset {
    id: string;
    title: string;
    description: string;
    /** What Polo found that suggests it */
    evidence: string[];
    /** What it takes for granted */
    assumes?: string;
    /** The options as the files write them: commands from the root of the repository */
    configuration: TConfigurationValue;
    /** The same, as a polo.yaml of the folder */
    repositoryFile: string;
}

/** The polo.yaml of the application's folder, which the sessions take over its options */
export interface IRepositoryFile {
    path: string;
    content: string;
    warnings: string[];
    /** Why a session would fail on it */
    error?: string;
    /** It is a configuration of Polo itself: the sessions leave it out */
    ignored: boolean;
    leftOut: string[];
}

export interface IDetection {
    remote: string;
    branches: string[];
    branch: string;
    commit: string;
    folder: string;
    found: boolean;
    entries: { name: string; folder: boolean }[];
    repositoryFile: IRepositoryFile | null;
    presets: IPreset[];
}

export interface IDetectRequest {
    application?: string;
    remote: string;
    credentials?: { username?: string; password?: string };
    paths?: string[];
    branch?: string;
    main?: string;
}

/** detectAPI reads a branch of the remote: the application's folder, its polo.yaml, the presets its files suggest */
export const detectAPI = (detection: IDetectRequest) => request<IDetection>('POST', '/_polo_/api/configuration/detect', detection);
