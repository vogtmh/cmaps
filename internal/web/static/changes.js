var root="/"
var changesOverviewRequest = 0;

// using the changes API to update the announcementbar
function updateChangesOverview() {
  let limit = $("#limit").val()
  var request = ++changesOverviewRequest;
  var includeRemoved = $("#includeRemoved").prop("checked");
  $("#activity").show();
  $.ajax({
    url: 'rest/changes/?maxresults=' + limit + (includeRemoved ? '&includeRemoved=1' : ''),
    async: true,
    type: 'get',
    dataType: 'JSON',
    success: function(result){
        if (request !== changesOverviewRequest) { return; }
        var outputstring = '';

        for (var i = 0; i < result.changes.length; i++) {
          var counter = result.changes[i];
          if (counter.type=='Title') {
            outputstring+='<a href="'+root+'?findme='+counter.fullname+'">'
                          +'<div class="announceplate" style="float:left">'
                          +'<div class="announceavatar" style="background-image: url(avatarcache/'+ counter.avatar + '.jpg), url(images/noavatar2.png);"></div>'
                          +'<div class="announcetextbox">'
                          +'<div class="announcetext">'
                          +counter.fullname + '<br />' + counter.newvalue + '<br />'
                          +'<span style="text-decoration: line-through; color:#c0c0c0;">'+ counter.oldvalue + '</span>'
                          +'</div></div>'
                          +'<div class="announcedate" style="background-color:#393a3c;">' + counter.timestamp + '</div>'
                          +'<div class="announcetype" style="background-color:#0000CC;">Title</div>'
                          +'</div>'
                          +'</a>';
          }
          if (counter.type=='Employee') {
            outputstring+='<a href="'+root+'?findme='+counter.fullname+'">'
                          +'<div class="announceplate" style="float:left">'
                          +'<div class="announceavatar" style="background-image: url(avatarcache/'+ counter.avatar + '.jpg), url(images/noavatar2.png);"></div>'
                          +'<div class="announcetextbox">'
                          +'<div class="announcetext">'
                          +counter.fullname + '<br />' + counter.newvalue + '<br />'
                          +'</div></div>'
                          +'<div class="announcedate" style="background-color:#393a3c;">' + counter.timestamp + '</div>'
                          +'<div class="announcetype" style="background-color:#00CC00;">New</div>'
                          +'</div>';
                          +'</a>';
          }
          if (counter.type === 'Removed') {
            var plate = $('<div class="announceplate" style="float:left"></div>');
            $('<div class="announceavatar"></div>').css('background-image',
              'url(avatarcache/' + encodeURIComponent(counter.avatar || '') + '.jpg), url(images/noavatar2.png)').appendTo(plate);
            var text = $('<div class="announcetext"></div>')
              .append(document.createTextNode(counter.fullname || ''), $('<br>'),
                document.createTextNode('Removed from map'), $('<br>'),
                document.createTextNode(counter.oldvalue || ''));
            $('<div class="announcetextbox"></div>').append(text).appendTo(plate);
            $('<div class="announcedate" style="background-color:#393a3c"></div>')
              .text(counter.timestamp).appendTo(plate);
            $('<div class="announcetype" style="background-color:#a63b32"></div>')
              .text('Removed').appendTo(plate);
            outputstring += plate[0].outerHTML;
          }

        }
        announceLive = result.changes.length ? result.changes[0].id : 0;
        $("#announcementbar_body").html(outputstring);
        $("#activity").hide();
    },
    error: function(){
        if (request !== changesOverviewRequest) { return; }
        $("#announcementbar_body").text('Could not load changes.');
        $("#activity").hide();
    }
  });
}
