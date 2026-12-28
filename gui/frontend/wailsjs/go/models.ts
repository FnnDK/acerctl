export namespace apps {
	
	export class Entry {
	    id: string;
	    name: string;
	    generic?: string;
	    comment?: string;
	    keywords?: string[];
	    icon?: string;
	    match: string[];
	    via?: string;
	    via_kind?: string;
	    flatpak?: string;
	
	    static createFrom(source: any = {}) {
	        return new Entry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.generic = source["generic"];
	        this.comment = source["comment"];
	        this.keywords = source["keywords"];
	        this.icon = source["icon"];
	        this.match = source["match"];
	        this.via = source["via"];
	        this.via_kind = source["via_kind"];
	        this.flatpak = source["flatpak"];
	    }
	}
	export class Process {
	    match: string;
	    name: string;
	    kind: string;
	    icon?: string;
	    count: number;
	
	    static createFrom(source: any = {}) {
	        return new Process(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.match = source["match"];
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.icon = source["icon"];
	        this.count = source["count"];
	    }
	}

}

export namespace devicetest {
	
	export class Check {
	    area: string;
	    kind: string;
	    subject: string;
	    status: string;
	    detail: string;
	    args: string[];
	
	    static createFrom(source: any = {}) {
	        return new Check(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.area = source["area"];
	        this.kind = source["kind"];
	        this.subject = source["subject"];
	        this.status = source["status"];
	        this.detail = source["detail"];
	        this.args = source["args"];
	    }
	}
	export class PowerOff {
	    bootID: string;
	    before: number;
	    isDone: boolean;
	
	    static createFrom(source: any = {}) {
	        return new PowerOff(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.bootID = source["bootID"];
	        this.before = source["before"];
	        this.isDone = source["isDone"];
	    }
	}
	export class Result {
	    finishedAt: number;
	    product: string;
	    version: string;
	    checks: Check[];
	    report: string;
	    issueURL: string;
	    formURL: string;
	    isReported: boolean;
	    powerOff?: PowerOff;
	
	    static createFrom(source: any = {}) {
	        return new Result(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.finishedAt = source["finishedAt"];
	        this.product = source["product"];
	        this.version = source["version"];
	        this.checks = this.convertValues(source["checks"], Check);
	        this.report = source["report"];
	        this.issueURL = source["issueURL"];
	        this.formURL = source["formURL"];
	        this.isReported = source["isReported"];
	        this.powerOff = this.convertValues(source["powerOff"], PowerOff);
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

export namespace main {
	
	export class FanSetting {
	    mode: string;
	    speed?: number;
	
	    static createFrom(source: any = {}) {
	        return new FanSetting(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.speed = source["speed"];
	    }
	}
	export class Scenario {
	    name: string;
	    mode_ac?: string;
	    mode_battery?: string;
	    fans?: Record<string, FanSetting>;
	    kbd_timeout_s?: number;
	    apps?: string[];
	
	    static createFrom(source: any = {}) {
	        return new Scenario(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.mode_ac = source["mode_ac"];
	        this.mode_battery = source["mode_battery"];
	        this.fans = this.convertValues(source["fans"], FanSetting, true);
	        this.kbd_timeout_s = source["kbd_timeout_s"];
	        this.apps = source["apps"];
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
	export class Titlebar {
	    client: boolean;
	    left: string[];
	    right: string[];
	    icons: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new Titlebar(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.client = source["client"];
	        this.left = source["left"];
	        this.right = source["right"];
	        this.icons = source["icons"];
	    }
	}

}

