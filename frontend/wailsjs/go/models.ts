export namespace auth {
	
	export class State {
	    status: string;
	    userId?: string;
	    email?: string;
	    name?: string;
	    userCode?: string;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new State(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.userId = source["userId"];
	        this.email = source["email"];
	        this.name = source["name"];
	        this.userCode = source["userCode"];
	        this.error = source["error"];
	    }
	}

}

export namespace catalog {
	
	export class Notice {
	    text: string;
	    url?: string;
	
	    static createFrom(source: any = {}) {
	        return new Notice(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.text = source["text"];
	        this.url = source["url"];
	    }
	}

}

export namespace installer {
	
	export class ProductState {
	    id: string;
	    name: string;
	    description: string;
	    kind: string;
	    manifest: string;
	    installer?: string;
	    download?: string;
	    installSubdir: string;
	    executable: string;
	    iconUrl?: string;
	    launchArgs?: string[];
	    shortcutName?: string;
	    shortcutIconUrl?: string;
	    consoleExecutable?: string;
	    env?: Record<string, string>;
	    installed: boolean;
	    installedVersion: string;
	    latestVersion: string;
	    hasConsole: boolean;
	    updateAvailable: boolean;
	    path: string;
	
	    static createFrom(source: any = {}) {
	        return new ProductState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.kind = source["kind"];
	        this.manifest = source["manifest"];
	        this.installer = source["installer"];
	        this.download = source["download"];
	        this.installSubdir = source["installSubdir"];
	        this.executable = source["executable"];
	        this.iconUrl = source["iconUrl"];
	        this.launchArgs = source["launchArgs"];
	        this.shortcutName = source["shortcutName"];
	        this.shortcutIconUrl = source["shortcutIconUrl"];
	        this.consoleExecutable = source["consoleExecutable"];
	        this.env = source["env"];
	        this.installed = source["installed"];
	        this.installedVersion = source["installedVersion"];
	        this.latestVersion = source["latestVersion"];
	        this.hasConsole = source["hasConsole"];
	        this.updateAvailable = source["updateAvailable"];
	        this.path = source["path"];
	    }
	}

}

export namespace main {
	
	export class FolderChoice {
	    installDir: string;
	    target: string;
	    needsConfirm: boolean;
	    installed: number;
	
	    static createFrom(source: any = {}) {
	        return new FolderChoice(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.installDir = source["installDir"];
	        this.target = source["target"];
	        this.needsConfirm = source["needsConfirm"];
	        this.installed = source["installed"];
	    }
	}
	export class State {
	    installDir: string;
	    source: string;
	    products: installer.ProductState[];
	    launcherUpdate?: boolean;
	    notice?: catalog.Notice;
	
	    static createFrom(source: any = {}) {
	        return new State(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.installDir = source["installDir"];
	        this.source = source["source"];
	        this.products = this.convertValues(source["products"], installer.ProductState);
	        this.launcherUpdate = source["launcherUpdate"];
	        this.notice = this.convertValues(source["notice"], catalog.Notice);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

