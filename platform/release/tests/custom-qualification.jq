# Synthetic reviewed observations for one completed Ohio operator run.
def build($mode; $suffix):
  {buildId:($mode+"-"+$run),sourceAmiId:"ami-00000000000000001",amiId:("ami-"+$suffix),
   snapshotId:("snap-"+$suffix),manifestSha256:($suffix[0:1]*64),
   keyPair:(if $mode=="baseline" then "shiftbox-"+$run+"-baseline-"+$run else "operator-key" end),
   privateEncrypted:true,fromEmptyDirectory:true};
.schemaVersion = 2 |
.candidate.assets = ($rc[0].assets | map({key:.name,value:{id,sha256:(.digest|ltrimstr("sha256:"))}}) | from_entries) |
.customAmiBuild = {
  run:$run,region:"us-east-2",templateSha256:$p[0].customAmi.template.sha256,bundleSha256:$p[0].customAmi.guestBundle.sha256,
  guestAgentSHA256:$agent,guestUpdateKeySHA256:$key,guestAgentRelease:$p[0].runtimeCompatibility,
  baseline:build("baseline";"10000000000000000"),custom:build("custom";$suffix),
  familyValidated:true,familyReloaded:true,profileReloaded:true,workspaceEnrolled:true,
  workspaceImageId:("ami-"+$suffix),markerValue:("custom-"+$run),
  cleanup:{buildersRemoved:true,canaryRemoved:true,workspaceRemoved:true,volumesRemoved:true,imagesRemoved:true,
    snapshotsRemoved:true,generatedKeyRemoved:true,suppliedKeyPreserved:true,independentlyVerified:true}}
