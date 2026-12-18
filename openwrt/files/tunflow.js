'use strict';
'require network';

return network.registerProtocol('tunflow', {
	getI18n: function() { return 'TunFlow'; },
	getPackageName: function() { return 'tunflow'; },
	isCreateable: function() {
		return Promise.reject(_('Create the virtual interface in TunFlow first.'));
	},
	renderFormOptions: function() {}
});
